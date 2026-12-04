import { ChevronRightIcon, ClockIcon, CpuIcon, GitBranchIcon, GitCommitHorizontalIcon, GitMergeIcon, InfoIcon } from 'lucide-react'
import { isNotImplemented } from '@/api/client'
import type { EpicWorkSpan, SessionSummary, SpanGitKind, SpanOutcome, WorkSpan, WorkSpanGitRange } from '@/api/types'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { IssueLink } from '@/components/issue/issue-link'
import { IssueKey } from '@/components/issue/meta'
import { SessionBadge } from '@/components/session/session-badge'
import { Badge } from '@/components/ui/badge'
import { formatDuration, formatKst } from '@/lib/time'
import { cn } from '@/lib/utils'

export type WorkSpanItem = WorkSpan | EpicWorkSpan

const OUTCOME_META: Record<SpanOutcome, { label: string; variant: 'primary' | 'info' | 'warning' | 'outline' | 'destructive' }> = {
  completed: { label: '완료', variant: 'primary' },
  handed_off: { label: '인계', variant: 'info' },
  abandoned: { label: '중단', variant: 'warning' },
  expired: { label: '만료', variant: 'outline' },
  taken_over: { label: '인수됨', variant: 'destructive' },
}

const GIT_KIND_META: Record<SpanGitKind, { label: string; variant: 'outline' | 'success' }> = {
  work: { label: '작업', variant: 'outline' },
  merged: { label: '병합', variant: 'success' },
}

function shortSha(sha: string): string {
  return sha.slice(0, 7)
}

function spanSessionSummary(span: WorkSpan): SessionSummary {
  return {
    id: span.id,
    actor: span.actor,
    session_id: span.session_id,
    host: span.client_host,
    user_id: span.user_id ?? undefined,
    stale: false,
  }
}

function hasIssueTitle(span: WorkSpanItem): span is EpicWorkSpan {
  return 'issue_key' in span && typeof span.issue_key === 'string'
}

export function SpanStatusBadge({ span }: { span: Pick<WorkSpan, 'active' | 'outcome'> }) {
  if (span.active || span.outcome === null) {
    return <Badge variant="success">진행 중</Badge>
  }
  const meta = OUTCOME_META[span.outcome]
  if (!meta) {
    return <Badge variant="outline">{span.outcome}</Badge>
  }
  return <Badge variant={meta.variant}>{meta.label}</Badge>
}

function GitRangeCard({ range, defaultExpanded = false }: { range: WorkSpanGitRange; defaultExpanded?: boolean }) {
  const kindMeta = GIT_KIND_META[range.kind] ?? { label: range.kind, variant: 'outline' as const }
  const commits = range.commits ?? []
  const shaRange = range.head_sha ? `${shortSha(range.base_sha)}..${shortSha(range.head_sha)}` : shortSha(range.base_sha)

  return (
    <div className="rounded-md border border-border/70 bg-background/50 px-2.5 py-2 text-xs">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <Badge variant={kindMeta.variant}>{kindMeta.label}</Badge>
        <span className="font-mono text-[0.6875rem] text-foreground/90 break-all">{range.repo_id}</span>
        <span className="inline-flex items-center gap-1 font-mono text-[0.6875rem] text-muted-foreground">
          <GitBranchIcon className="size-3 shrink-0" aria-hidden="true" />
          <span className="break-all">{range.branch}</span>
        </span>
        <span className="font-mono text-[0.6875rem] text-muted-foreground tabular-nums" title={range.head_sha ? `${range.base_sha}..${range.head_sha}` : range.base_sha}>
          {shaRange}
        </span>
        {range.integration_sha ? (
          <Badge variant="info" className="font-mono" title={`통합 커밋 ${range.integration_sha}`}>
            <GitMergeIcon className="size-3" aria-hidden="true" />
            통합 {shortSha(range.integration_sha)}
          </Badge>
        ) : null}
        <span className="ml-auto inline-flex items-center gap-1 text-[0.6875rem] tabular-nums text-muted-foreground">
          <GitCommitHorizontalIcon className="size-3 shrink-0" aria-hidden="true" />
          {range.commit_count}커밋
        </span>
      </div>

      {commits.length > 0 ? (
        <details open={defaultExpanded} className="group mt-1.5">
          <summary className="flex cursor-pointer list-none items-center gap-1 text-[0.6875rem] text-muted-foreground select-none hover:text-foreground [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon className="size-3 shrink-0 transition-transform group-open:rotate-90" aria-hidden="true" />
            <span>커밋 {commits.length}건 보기</span>
            {range.commit_count > commits.length ? (
              <span className="text-[0.625rem] text-muted-foreground/80">(전체 {range.commit_count}건 중 {commits.length}건)</span>
            ) : null}
          </summary>
          <ul className="mt-1.5 space-y-1 border-t border-border/50 pt-1.5">
            {commits.map((commit) => (
              <li key={commit.id} className="flex items-baseline gap-2 text-[0.6875rem]">
                <span className="shrink-0 font-mono text-primary/90 tabular-nums" title={commit.sha}>
                  {shortSha(commit.sha)}
                </span>
                <span className="min-w-0 flex-1 truncate text-foreground/90" title={commit.subject}>
                  {commit.subject}
                </span>
                <span className="shrink-0 font-mono text-[0.625rem] tabular-nums text-muted-foreground">
                  {commit.files_changed}파일
                </span>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </div>
  )
}

export interface WorkSpanTimelineProps {
  spans?: readonly WorkSpanItem[]
  total?: number
  isPending?: boolean
  error?: unknown
  onRetry?: () => void
  /** 각 구간에 이슈 키 링크를 표시한다(에픽 롤업·세션 상세). */
  showIssue?: boolean
  /** 각 구간에 SessionBadge를 표시한다. 세션 상세 안에서는 false로 생략할 수 있다. */
  showSession?: boolean
  /** 커밋 목록을 기본 펼침 상태로 렌더링할지 여부. */
  defaultExpanded?: boolean
  emptyMessage?: string
  className?: string
}

/** 작업 구간과 다중 저장소 Git 커밋 이력을 시간순 타임라인으로 표시한다. */
export function WorkSpanTimeline({
  spans,
  total,
  isPending = false,
  error,
  onRetry,
  showIssue = false,
  showSession = true,
  defaultExpanded = false,
  emptyMessage = '기록된 작업 구간이 없습니다.',
  className,
}: WorkSpanTimelineProps) {
  if (isPending) return <Loading className={cn('py-4', className)} />

  if (error) {
    if (isNotImplemented(error)) {
      return (
        <div
          role="status"
          className={cn(
            'flex items-start gap-2.5 rounded-lg border border-border/70 bg-muted/30 px-3.5 py-3 text-xs text-muted-foreground',
            className,
          )}
        >
          <InfoIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground/80" aria-hidden="true" />
          <div>
            <div className="font-medium text-foreground/90">PostgreSQL 저장소 전용 기능입니다</div>
            <p className="mt-0.5 leading-relaxed">
              현재 서버는 SQLite 단독 모드로 실행 중이어서 작업 구간과 Git 커밋 타임라인을 조회할 수 없습니다.
            </p>
          </div>
        </div>
      )
    }
    return <QueryError error={error} onRetry={onRetry} className={cn('m-0', className)} />
  }

  const items = spans ?? []
  if (items.length === 0) {
    return (
      <div className={cn('rounded-lg border border-border/70', className)}>
        <EmptyState className="py-6">{emptyMessage}</EmptyState>
      </div>
    )
  }

  const displayTotal = total ?? items.length

  return (
    <div className={cn('overflow-hidden rounded-lg border border-border/70 bg-card/30', className)}>
      <ul className="divide-y divide-border/60">
        {items.map((span) => {
          const duration = formatDuration(span.started_at, span.ended_at)
          const ranges = span.git_ranges ?? []
          const issueKey = hasIssueTitle(span) ? span.issue_key : span.issue
          const issueTitle = hasIssueTitle(span) ? span.issue_title : null

          return (
            <li key={span.id} className="space-y-2 px-3.5 py-3">
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                <SpanStatusBadge span={span} />
                {showIssue && issueKey ? (
                  <IssueLink
                    issueKey={issueKey}
                    className="inline-flex min-w-0 items-center gap-1.5 rounded border border-border/70 bg-background/60 px-1.5 py-0.5 text-xs transition-colors hover:border-ring hover:bg-accent"
                  >
                    <IssueKey issueKey={issueKey} className="text-foreground/90" />
                    {issueTitle ? <span className="max-w-60 truncate text-muted-foreground">{issueTitle}</span> : null}
                  </IssueLink>
                ) : null}
                {showSession ? <SessionBadge session={spanSessionSummary(span)} link /> : null}
                {span.model ? (
                  <Badge variant="outline" className="font-mono" title={`실행 모델 ${span.model}`}>
                    <CpuIcon className="size-3" aria-hidden="true" />
                    {span.model}
                  </Badge>
                ) : null}
                <span className="ml-auto inline-flex flex-wrap items-center gap-1.5 font-mono text-[0.6875rem] tabular-nums text-muted-foreground">
                  <ClockIcon className="size-3 shrink-0" aria-hidden="true" />
                  <time dateTime={span.started_at} title={`${formatKst(span.started_at)} KST`}>
                    {formatKst(span.started_at)}
                  </time>
                  <span>~</span>
                  {span.ended_at ? (
                    <time dateTime={span.ended_at} title={`${formatKst(span.ended_at)} KST`}>
                      {formatKst(span.ended_at)}
                    </time>
                  ) : (
                    <span className="text-emerald-400">진행 중</span>
                  )}
                  {duration ? <span className="text-foreground/75">({duration})</span> : null}
                </span>
              </div>

              {span.summary ? (
                <p className="text-xs leading-relaxed text-foreground/90 break-words">{span.summary}</p>
              ) : null}

              {ranges.length > 0 ? (
                <div className="space-y-1.5">
                  {ranges.map((range) => (
                    <GitRangeCard key={range.id} range={range} defaultExpanded={defaultExpanded} />
                  ))}
                </div>
              ) : null}
            </li>
          )
        })}
      </ul>
      {displayTotal > items.length ? (
        <div className="border-t border-border/60 px-3 py-2 text-center text-[0.6875rem] text-muted-foreground">
          총 {displayTotal}건 중 최근 {items.length}건 표시
        </div>
      ) : null}
    </div>
  )
}
