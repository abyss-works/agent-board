import { Link, useParams } from 'react-router'
import { useSpec, useSpecRevisions, useSpecs } from '@/api/context-queries'
import { useAppState } from '@/app/state'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { PageHeader } from '@/components/layout/page-header'
import { Markdown } from '@/components/markdown'
import { SessionBadge } from '@/components/session/session-badge'
import { Badge } from '@/components/ui/badge'

export function SpecsPage() {
  const { project } = useAppState()
  const specs = useSpecs(project)
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PageHeader title="스펙" meta={project ?? '프로젝트를 고르세요'} />
      <div className="min-h-0 flex-1 overflow-y-auto">
        {specs.isPending && project ? <Loading /> : null}
        {specs.isError ? <QueryError error={specs.error} onRetry={() => void specs.refetch()} /> : null}
        {specs.data && specs.data.items.length === 0 ? <EmptyState>스펙 문서가 없습니다.</EmptyState> : null}
        <ul>
          {specs.data?.items.map((s) => {
            const showUpdated = s.updated_session && s.updated_session.id !== s.created_session?.id
            return (
              <li key={s.slug}>
                <Link
                  to={`/specs/${encodeURIComponent(s.project)}/${encodeURIComponent(s.slug)}`}
                  className="flex flex-wrap items-center gap-3 border-b border-border/60 px-4 py-2 hover:bg-accent/40"
                >
                  <span className="truncate text-[0.8125rem]">{s.title || s.slug}</span>
                  <span className="font-mono text-[0.6875rem] text-muted-foreground">{s.slug}</span>
                  <div className="ml-auto flex flex-wrap items-center gap-1.5">
                    {s.created_session ? <SessionBadge session={s.created_session} label="생성" compact className="max-w-44" /> : null}
                    {showUpdated && s.updated_session ? (
                      <SessionBadge session={s.updated_session} label="수정" compact className="max-w-44" />
                    ) : null}
                    <Badge variant="outline">개정 {s.current_revision_no}</Badge>
                  </div>
                </Link>
              </li>
            )
          })}
        </ul>
      </div>
    </div>
  )
}

export function SpecHistoryPage() {
  const { project = '', slug = '' } = useParams()
  const spec = useSpec(project, slug)
  const revs = useSpecRevisions(project, slug)
  const items = [...(revs.data?.items ?? [])].sort((a, b) => b.revision_no - a.revision_no)
  const doc = spec.data
  const showUpdated = doc?.updated_session && doc.updated_session.id !== doc.created_session?.id

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <PageHeader title={`스펙 개정 이력 · ${slug}`} meta={project}>
        <Link to="/specs" className="text-xs text-muted-foreground hover:underline">목록</Link>
      </PageHeader>
      {doc && (doc.created_session || doc.updated_session) ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2 border-b bg-card/30 px-4 py-2">
          {doc.created_session ? <SessionBadge session={doc.created_session} label="생성" link /> : null}
          {showUpdated && doc.updated_session ? <SessionBadge session={doc.updated_session} label="수정" link /> : null}
        </div>
      ) : null}
      <div className="min-h-0 flex-1 overflow-y-auto">
        {revs.isPending ? <Loading /> : null}
        {revs.isError ? <QueryError error={revs.error} onRetry={() => void revs.refetch()} /> : null}
        {revs.data && items.length === 0 ? <EmptyState>개정이 없습니다.</EmptyState> : null}
        {items.map((r, i) => (
          <details key={r.id} open={i === 0} className="border-b border-border/60 px-4 py-3">
            <summary className="flex cursor-pointer flex-wrap items-center gap-2 text-xs">
              <Badge variant={i === 0 ? 'success' : 'outline'}>개정 {r.revision_no}{i === 0 ? ' · 현재' : ''}</Badge>
              <span className="truncate">{r.change_summary || r.title}</span>
              <span className="ml-auto flex flex-wrap items-center gap-x-2 text-[0.6875rem] text-muted-foreground">
                <span>{r.created_by}</span>
                {r.session_id ? (
                  <span className="font-mono">
                    {r.session_id}
                    {r.client_host ? ` · ${r.client_host}` : ''}
                  </span>
                ) : null}
                {r.user_id ? <span>지시 {r.user_id}</span> : null}
                <span className="tabular-nums">{r.created_at}</span>
              </span>
            </summary>
            <Markdown source={r.content} className="mt-3" />
          </details>
        ))}
      </div>
    </div>
  )
}
