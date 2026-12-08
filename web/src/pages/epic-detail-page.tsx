import { ArrowLeftIcon } from 'lucide-react'
import { Link, useNavigate, useParams } from 'react-router'
import { useEpic } from '@/api/context-queries'
import type { Epic } from '@/api/context-types'
import { useEpicSpans } from '@/api/queries'
import { Loading, QueryError } from '@/components/feedback'
import { IssueLink } from '@/components/issue/issue-link'
import { ActorChip, IssueKey } from '@/components/issue/meta'
import { Markdown } from '@/components/markdown'
import { SessionBadge } from '@/components/session/session-badge'
import { WorkSpanTimeline } from '@/components/span/work-span-timeline'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { formatKst } from '@/lib/time'

const EPIC_SPAN_LIMIT = 100

function epicStatusBadge(status: Epic['status']) {
  if (status === 'open') return <Badge variant="success">열림</Badge>
  if (status === 'deleted') return <Badge variant="destructive">삭제됨</Badge>
  return <Badge variant="default">닫힘</Badge>
}

export function EpicDetailContent({ epicKey }: { epicKey: string }) {
  const navigate = useNavigate()
  const epicQuery = useEpic(epicKey)
  const spansQuery = useEpicSpans(epicKey, { limit: EPIC_SPAN_LIMIT })

  if (epicQuery.isPending) return <Loading />
  if (epicQuery.isError) {
    return (
      <div className="p-4">
        <QueryError error={epicQuery.error} onRetry={() => void epicQuery.refetch()} className="m-0" />
        <Link to="/stages" className="mt-3 inline-block text-xs text-primary hover:underline">
          에픽·마일스톤 목록으로
        </Link>
      </div>
    )
  }

  const epic = epicQuery.data
  const spanTotal = spansQuery.data?.total ?? 0
  const commitTotal = (spansQuery.data?.items ?? []).reduce(
    (sum, sp) => sum + (sp.git_ranges ?? []).reduce((rSum, r) => rSum + r.commit_count, 0),
    0,
  )

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-2 border-b px-4">
        <Button variant="ghost" size="icon-sm" onClick={() => navigate(-1)} title="뒤로">
          <ArrowLeftIcon />
        </Button>
        <Link to="/stages" className="text-xs text-muted-foreground hover:text-foreground">
          에픽·마일스톤
        </Link>
        <span className="text-muted-foreground/50">/</span>
        <span className="font-mono text-xs font-medium">{epic.key}</span>
        {epicStatusBadge(epic.status)}
        <span className="ml-auto font-mono text-[0.6875rem] text-muted-foreground">{epic.project}</span>
      </header>

      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-4xl space-y-6 px-6 py-5">
          <section aria-label="에픽 정보" className="space-y-3">
            <h1 className="text-lg leading-snug font-semibold tracking-tight">{epic.title}</h1>

            <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-[0.6875rem] text-muted-foreground">
              {epic.source_issue_key ? (
                <span className="inline-flex items-center gap-1.5">
                  <span>원본 이슈</span>
                  <IssueLink issueKey={epic.source_issue_key} className="inline-flex items-center hover:underline">
                    <IssueKey issueKey={epic.source_issue_key} className="text-primary" />
                  </IssueLink>
                </span>
              ) : null}
              {epic.created_by ? (
                <span className="inline-flex items-center gap-1">
                  <span>생성</span>
                  <ActorChip actor={epic.created_by} className="text-[0.6875rem]" />
                  {epic.created_at ? <time dateTime={epic.created_at} className="font-mono tabular-nums">{formatKst(epic.created_at)}</time> : null}
                </span>
              ) : null}
              {epic.updated_at ? (
                <span className="inline-flex items-center gap-1">
                  <span>수정</span>
                  {epic.updated_by ? <ActorChip actor={epic.updated_by} className="text-[0.6875rem]" /> : null}
                  <time dateTime={epic.updated_at} className="font-mono tabular-nums">{formatKst(epic.updated_at)}</time>
                </span>
              ) : null}
            </div>

            {epic.created_session || epic.updated_session ? (
              <div className="flex flex-wrap items-center gap-1.5">
                {epic.created_session ? <SessionBadge session={epic.created_session} label="생성" link /> : null}
                {epic.updated_session && epic.updated_session.id !== epic.created_session?.id ? (
                  <SessionBadge session={epic.updated_session} label="수정" link />
                ) : null}
              </div>
            ) : null}

            {epic.description ? (
              <div className="rounded-lg border border-border/70 bg-card/30 px-4 py-3">
                <Markdown source={epic.description} />
              </div>
            ) : null}
          </section>

          <section aria-label="소속 이슈 작업 구간" className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-xs font-semibold text-muted-foreground">소속 이슈 작업 구간 · Git 타임라인</h2>
              <Badge variant="outline" className="tabular-nums">
                구간 {spanTotal}
              </Badge>
              <Badge variant="outline" className="tabular-nums">
                커밋 {commitTotal}
              </Badge>
            </div>
            <WorkSpanTimeline
              spans={spansQuery.data?.items}
              total={spansQuery.data?.total}
              isPending={spansQuery.isPending}
              error={spansQuery.error}
              onRetry={() => void spansQuery.refetch()}
              showIssue
              emptyMessage="이 에픽의 소속 이슈에 기록된 작업 구간이 없습니다."
            />
          </section>
        </div>
      </div>
    </div>
  )
}

export function EpicDetailPage() {
  const { key = '' } = useParams()
  return <EpicDetailContent epicKey={key} />
}
