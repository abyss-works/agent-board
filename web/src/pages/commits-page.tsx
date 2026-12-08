import { ClockIcon, CpuIcon, GitBranchIcon, GitCommitHorizontalIcon, SearchIcon, ServerIcon } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useCommitLookup } from '@/api/queries'
import type { CommitAttribution, SpanGitKind } from '@/api/types'
import { EmptyState, FieldError, Loading, QueryError } from '@/components/feedback'
import { IssueLink } from '@/components/issue/issue-link'
import { ActorChip, IssueKey } from '@/components/issue/meta'
import { PageHeader } from '@/components/layout/page-header'
import { SpanStatusBadge } from '@/components/span/work-span-timeline'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { sessionDetailPath } from '@/lib/session-tree'
import { formatKstDate, formatKstTime } from '@/lib/time'

const COMMIT_SHA_RE = /^[0-9a-f]{7,40}$/
const SHA_VALIDATION_MESSAGE = '커밋 SHA 접두사는 7~40자의 16진수(0-9, a-f)여야 합니다.'

const GIT_KIND_META: Record<SpanGitKind, { label: string; variant: 'outline' | 'success' }> = {
  work: { label: '작업', variant: 'outline' },
  merged: { label: '병합', variant: 'success' },
}

function shortSha(sha: string): string {
  return sha.slice(0, 7)
}

function formatKstDateTime(iso: string): string {
  return `${formatKstDate(iso)} ${formatKstTime(iso)}`
}

function validateSha(raw: string): string | null {
  const normalized = raw.trim().toLowerCase()
  if (normalized === '') return null
  return COMMIT_SHA_RE.test(normalized) ? null : SHA_VALIDATION_MESSAGE
}

export interface CommitSearchFormProps {
  sha: string
  repo: string
  validationError: string | null
  onShaChange: (value: string) => void
  onRepoChange: (value: string) => void
  onSubmit: () => void
}

export function CommitSearchForm({
  sha,
  repo,
  validationError,
  onShaChange,
  onRepoChange,
  onSubmit,
}: CommitSearchFormProps) {
  const handleSubmit = (e: FormEvent) => {
    e.preventDefault()
    onSubmit()
  }

  return (
    <form onSubmit={handleSubmit} className="border-b px-4 py-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-56 flex-1 max-w-sm">
          <Input
            type="text"
            value={sha}
            onChange={(e) => onShaChange(e.target.value)}
            placeholder="커밋 SHA 접두사 (7~40자 16진수)"
            aria-label="커밋 SHA 접두사"
            aria-invalid={Boolean(validationError)}
            className="h-8 font-mono text-xs"
          />
        </div>
        <div className="min-w-44 flex-1 max-w-xs">
          <Input
            type="text"
            value={repo}
            onChange={(e) => onRepoChange(e.target.value)}
            placeholder="저장소 필터 (선택, 예: org/repo)"
            aria-label="저장소 필터"
            className="h-8 font-mono text-xs"
          />
        </div>
        <Button type="submit" size="sm" className="h-8">
          <SearchIcon className="size-3.5" />
          조회
        </Button>
      </div>
      <FieldError message={validationError} />
    </form>
  )
}

function CommitAttributionCard({ item }: { item: CommitAttribution }) {
  const kindMeta = GIT_KIND_META[item.kind] ?? { label: item.kind, variant: 'outline' as const }
  const isSpanActive = item.span_ended_at == null && item.span_outcome == null

  return (
    <li className="rounded-lg border border-border/70 bg-card/40 p-3.5 text-xs">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
        <span
          className="inline-flex items-center gap-1 font-mono text-xs font-semibold text-primary tabular-nums"
          title={item.sha}
        >
          <GitCommitHorizontalIcon className="size-3.5 shrink-0" aria-hidden="true" />
          {shortSha(item.sha)}
        </span>
        <Badge variant={kindMeta.variant}>{kindMeta.label}</Badge>
        <SpanStatusBadge span={{ active: isSpanActive, outcome: item.span_outcome ?? null }} />
        <IssueLink
          issueKey={item.issue}
          className="inline-flex items-center rounded border border-border/80 bg-background/60 px-1.5 py-0.5 transition-colors hover:border-ring hover:bg-accent"
          title={`이슈 ${item.issue} 열기`}
        >
          <IssueKey issueKey={item.issue} className="text-foreground/90" />
        </IssueLink>
        {item.epic_key ? (
          <Link
            to={`/epics/${encodeURIComponent(item.epic_key)}`}
            className="inline-flex items-center rounded border border-primary/35 bg-primary/10 px-1.5 py-0.5 font-mono text-[0.6875rem] text-primary transition-colors hover:bg-primary/20"
            title={`에픽 ${item.epic_key} 열기`}
          >
            {item.epic_key}
          </Link>
        ) : null}
        {item.files_changed !== undefined ? (
          <span className="ml-auto font-mono text-[0.6875rem] tabular-nums text-muted-foreground">
            {item.files_changed}파일
          </span>
        ) : null}
      </div>

      {item.subject ? (
        <p className="mt-2 text-[0.8125rem] font-medium text-foreground break-words">{item.subject}</p>
      ) : null}

      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[0.6875rem] text-muted-foreground">
        <span className="font-mono text-foreground/85 break-all">{item.repo_id}</span>
        <span className="inline-flex items-center gap-1 font-mono">
          <GitBranchIcon className="size-3 shrink-0" aria-hidden="true" />
          <span className="break-all">{item.branch}</span>
        </span>
      </div>

      <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-border/50 pt-2 text-[0.6875rem] text-muted-foreground">
        <ActorChip actor={item.actor} />
        <Link
          to={sessionDetailPath({ actor: item.actor, session_id: item.session_id })}
          className="font-mono text-foreground/85 hover:text-primary hover:underline break-all"
        >
          {item.session_id}
        </Link>
        {item.model ? (
          <span className="inline-flex items-center gap-1 font-mono text-foreground/80">
            <CpuIcon className="size-3 shrink-0" aria-hidden="true" />
            {item.model}
          </span>
        ) : null}
        {item.client_host ? (
          <span className="inline-flex items-center gap-1 font-mono">
            <ServerIcon className="size-3 shrink-0" aria-hidden="true" />
            {item.client_host}
          </span>
        ) : null}
        <span className="ml-auto inline-flex items-center gap-1 font-mono tabular-nums">
          <ClockIcon className="size-3 shrink-0" aria-hidden="true" />
          {item.committed_at ? (
            <time dateTime={item.committed_at} title="커밋 시각 (KST)">
              {formatKstDateTime(item.committed_at)} KST
            </time>
          ) : (
            <time dateTime={item.span_started_at} title="작업 구간 시작 시각 (KST)">
              {formatKstDateTime(item.span_started_at)} KST
            </time>
          )}
        </span>
      </div>
    </li>
  )
}

export function CommitsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const querySha = (searchParams.get('sha') ?? '').trim().toLowerCase()
  const queryRepo = (searchParams.get('repo') ?? '').trim()

  const [draft, setDraft] = useState({ baseSha: querySha, baseRepo: queryRepo, sha: querySha, repo: queryRepo })
  const shaInput = draft.baseSha === querySha && draft.baseRepo === queryRepo ? draft.sha : querySha
  const repoInput = draft.baseSha === querySha && draft.baseRepo === queryRepo ? draft.repo : queryRepo

  const validationError = validateSha(shaInput) ?? validateSha(querySha)
  const validQuerySha = querySha !== '' && validateSha(querySha) === null ? querySha : null

  const lookupQuery = useCommitLookup(validQuerySha, queryRepo || null)

  const handleShaChange = (value: string) => {
    setDraft({ baseSha: querySha, baseRepo: queryRepo, sha: value, repo: repoInput })
  }

  const handleRepoChange = (value: string) => {
    setDraft({ baseSha: querySha, baseRepo: queryRepo, sha: shaInput, repo: value })
  }

  const handleSubmit = () => {
    const nextSha = shaInput.trim().toLowerCase()
    const nextRepo = repoInput.trim()
    setDraft({ baseSha: nextSha, baseRepo: nextRepo, sha: nextSha, repo: nextRepo })
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextSha) next.set('sha', nextSha)
        else next.delete('sha')
        if (nextRepo) next.set('repo', nextRepo)
        else next.delete('repo')
        return next
      },
      { replace: true },
    )
  }

  const items = lookupQuery.data?.items ?? []
  const total = lookupQuery.data?.total

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader
        title="커밋 역조회"
        meta={validQuerySha && total !== undefined ? `${total}건` : undefined}
      />
      <CommitSearchForm
        sha={shaInput}
        repo={repoInput}
        validationError={validationError}
        onShaChange={handleShaChange}
        onRepoChange={handleRepoChange}
        onSubmit={handleSubmit}
      />

      <div className="min-h-0 flex-1 overflow-y-auto">
        {validQuerySha === null ? (
          <EmptyState>
            {validationError
              ? '올바른 7~40자 16진수 커밋 SHA 접두사를 입력해 주세요.'
              : '커밋 SHA 접두사(7~40자 16진수)를 입력해 귀속된 이슈와 작업 구간을 조회하세요.'}
          </EmptyState>
        ) : lookupQuery.isPending ? (
          <Loading />
        ) : lookupQuery.error ? (
          <QueryError error={lookupQuery.error} onRetry={() => void lookupQuery.refetch()} />
        ) : items.length === 0 ? (
          <EmptyState>일치하는 커밋 귀속 기록이 없습니다.</EmptyState>
        ) : (
          <ul className="space-y-2.5 p-4">
            {items.map((item) => (
              <CommitAttributionCard key={`${item.span_id}-${item.range_id}-${item.sha}`} item={item} />
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}
