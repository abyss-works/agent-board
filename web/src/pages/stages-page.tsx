import { PencilIcon, PlusIcon, Trash2Icon } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { useEpics, useSetMilestoneStage, useStageMilestones } from '@/api/context-queries'
import type { StageMilestone } from '@/api/context-types'
import { useHealth } from '@/api/queries'
import type { Milestone, MilestoneStatus } from '@/api/types'
import { useAppState } from '@/app/state'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { PageHeader } from '@/components/layout/page-header'
import { MilestoneDeleteDialog } from '@/components/milestone/milestone-delete-dialog'
import { MilestoneDialog } from '@/components/milestone/milestone-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { STAGES, groupByStage } from '@/lib/context'
import { milestoneIssuesPath } from '@/lib/milestones'
import { toastError } from '@/lib/toast'

function toMilestone(m: StageMilestone): Milestone {
  const status: MilestoneStatus = m.status === 'closed' ? 'closed' : m.status === 'deleted' ? 'deleted' : 'open'
  return {
    id: m.id,
    project: m.project,
    name: m.name,
    description: m.description,
    target_date: m.target_date,
    status,
    progress: m.progress,
    closed_at: null,
    created_at: '',
    updated_at: '',
    created_by: '',
    updated_by: '',
    created_session: m.created_session,
    updated_session: m.updated_session,
  }
}

export interface MilestoneCardProps {
  m: StageMilestone
  next: (typeof STAGES)[number]['next']
  nextLabel: string | null
  showTargetDate: boolean
  stagePending: boolean
  onAdvance: (m: StageMilestone, next: NonNullable<(typeof STAGES)[number]['next']>, nextLabel: string | null) => void
  onEdit: (m: Milestone) => void
  onDelete: (m: Milestone) => void
}

export function MilestoneCard({ m, next, nextLabel, showTargetDate, stagePending, onAdvance, onEdit, onDelete }: MilestoneCardProps) {
  const percent = m.progress.total > 0 ? Math.round((m.progress.done / m.progress.total) * 100) : 0
  return (
    <li className="space-y-2 rounded-md border border-border/60 p-3">
      <div className="flex items-center gap-1">
        <Link
          to={milestoneIssuesPath(m.id)}
          className="min-w-0 flex-1 truncate text-[0.8125rem] font-medium hover:underline"
          title="이 마일스톤의 이슈 보기"
        >
          {m.name}
        </Link>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`${m.name} 수정`}
          title="수정"
          onClick={() => onEdit(toMilestone(m))}
        >
          <PencilIcon />
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label={`${m.name} 삭제`}
          title="삭제"
          onClick={() => onDelete(toMilestone(m))}
        >
          <Trash2Icon />
        </Button>
      </div>
      {showTargetDate && m.target_date ? <div className="text-[0.6875rem] text-muted-foreground">목표 {m.target_date}</div> : null}
      <div className="flex items-center gap-2">
        <div role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent} className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
          <div className="h-full rounded-full bg-indigo-400" style={{ width: `${percent}%` }} />
        </div>
        <span className="text-[0.6875rem] tabular-nums text-muted-foreground">{m.progress.done}/{m.progress.total}</span>
      </div>
      {next ? (
        <Button
          size="xs"
          variant="secondary"
          disabled={stagePending}
          onClick={() => onAdvance(m, next, nextLabel)}
        >
          {nextLabel}
        </Button>
      ) : null}
    </li>
  )
}

export function StagesPage() {
  const { project } = useAppState()
  const epics = useEpics(project)
  const milestones = useStageMilestones(project)
  const setStage = useSetMilestoneStage()
  const health = useHealth()
  const showTargetDate = health.data?.milestone_target_dates === true
  const groups = groupByStage(milestones.data?.items ?? [])
  const [creating, setCreating] = useState(false)
  const [editing, setEditing] = useState<Milestone | null>(null)
  const [deleting, setDeleting] = useState<Milestone | null>(null)

  const handleAdvance = (m: StageMilestone, next: NonNullable<(typeof STAGES)[number]['next']>, nextLabel: string | null) => {
    setStage.mutate(
      { id: m.id, status: next },
      { onSuccess: () => toast.success(`${m.name}: ${nextLabel}`), onError: (err) => toastError(err, '단계를 바꾸지 못했습니다') },
    )
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PageHeader title="에픽·마일스톤" meta={project ? `${project} · 에픽 → 마일스톤(계획·진행·완료) → 이슈` : '프로젝트를 고르세요'}>
        {project ? (
          <Button size="xs" onClick={() => setCreating(true)}>
            <PlusIcon />새 마일스톤
          </Button>
        ) : null}
      </PageHeader>
      <div className="min-h-0 flex-1 space-y-6 overflow-y-auto p-4">
        <section aria-label="에픽">
          <h3 className="mb-2 text-xs font-medium text-muted-foreground">에픽</h3>
          {epics.isPending && project ? <Loading /> : null}
          {epics.isError ? <QueryError error={epics.error} onRetry={() => void epics.refetch()} /> : null}
          {epics.data && epics.data.items.length === 0 ? <EmptyState>에픽이 없습니다.</EmptyState> : null}
          <ul className="space-y-1">
            {epics.data?.items.map((e) => (
              <li key={e.key}>
                <Link
                  to={`/epics/${encodeURIComponent(e.key)}`}
                  className="flex items-center gap-2 rounded-md px-2 py-1 text-xs transition-colors hover:bg-accent/50"
                >
                  <span className="font-mono text-primary">{e.key}</span>
                  <span className="truncate">{e.title}</span>
                  <Badge variant={e.status === 'open' ? 'success' : 'default'} className="ml-auto">
                    {e.status === 'open' ? '열림' : '닫힘'}
                  </Badge>
                </Link>
              </li>
            ))}
          </ul>
        </section>
        <section aria-label="마일스톤 단계" className="grid grid-cols-3 gap-4">
          {milestones.isError ? <QueryError error={milestones.error} onRetry={() => void milestones.refetch()} className="col-span-3" /> : null}
          {STAGES.map((s) => (
            <div key={s.value} className="space-y-2">
              <h3 className="flex items-center gap-2 text-xs font-medium text-muted-foreground">{s.label}<Badge variant="outline">{groups[s.value].length}</Badge></h3>
              <ul className="space-y-2">
                {groups[s.value].map((m) => (
                  <MilestoneCard
                    key={m.id}
                    m={m}
                    next={s.next}
                    nextLabel={s.nextLabel}
                    showTargetDate={showTargetDate}
                    stagePending={setStage.isPending}
                    onAdvance={handleAdvance}
                    onEdit={setEditing}
                    onDelete={setDeleting}
                  />
                ))}
              </ul>
              {milestones.data && groups[s.value].length === 0 ? <p className="text-[0.6875rem] text-muted-foreground">없음</p> : null}
            </div>
          ))}
        </section>
      </div>
      {project ? (
        <>
          <MilestoneDialog open={creating} onOpenChange={setCreating} projectKey={project} />
          <MilestoneDialog open={editing !== null} onOpenChange={(o) => !o && setEditing(null)} projectKey={project} milestone={editing ?? undefined} />
          <MilestoneDeleteDialog open={deleting !== null} onOpenChange={(o) => !o && setDeleting(null)} milestone={deleting} />
        </>
      ) : null}
    </div>
  )
}
