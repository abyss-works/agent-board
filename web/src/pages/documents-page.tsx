import { ArchiveIcon, FileTextIcon, SearchIcon, TerminalIcon, XIcon } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useDocuments, useRecords, type DocumentFilters } from '@/api/queries'
import { DOCUMENT_STATES, type DocumentKind, type DocumentState, type RecordDocument, type RecordSummary, type SessionSummary } from '@/api/types'
import { useAppState } from '@/app/state'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { LabelChip } from '@/components/issue/meta'
import { SnippetText } from '@/components/issue/issue-row'
import { PageHeader } from '@/components/layout/page-header'
import { SessionBadge } from '@/components/session/session-badge'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { documentKindOptions, documentPath } from '@/lib/documents'
import { DOCUMENT_STATE_LABEL, documentKindLabel } from '@/lib/labels'
import { cn } from '@/lib/utils'
import { FilterMenu } from './issues-page'

function csv(v: string | null): string[] {
  return v ? v.split(',').filter(Boolean) : []
}

interface DocumentRowData {
  project: string
  name: string
  kind: DocumentKind
  date: string | null
  title: string | null
  tags: string[]
  state: DocumentState
  snippet?: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
}

function fromRecordSummary(rec: RecordSummary): DocumentRowData {
  const recorded = rec.recorded_at ? rec.recorded_at.slice(0, 10) : null
  return {
    project: rec.project,
    name: rec.name,
    kind: rec.kind,
    date: recorded,
    title: rec.title || null,
    tags: rec.tags,
    state: rec.archived ? 'archived' : 'current',
    created_session: rec.created_session,
    updated_session: rec.updated_session,
  }
}

function DocumentRow({ doc, showProject }: { doc: DocumentRowData; showProject: boolean }) {
  const showUpdated = doc.updated_session && doc.updated_session.id !== doc.created_session?.id
  return (
    <Link
      to={documentPath(doc.project, doc.name)}
      className="flex items-start gap-3 border-b border-border/60 px-4 py-2 transition-colors last:border-b-0 hover:bg-accent/40"
    >
      <span className="w-28 shrink-0 pt-px text-[0.6875rem] tabular-nums text-muted-foreground">{doc.date ?? doc.name.slice(0, 10)}</span>
      {showProject ? <span className="w-10 shrink-0 pt-px font-mono text-[0.6875rem] text-muted-foreground">{doc.project}</span> : null}
      <Badge variant="outline" className="shrink-0">
        {documentKindLabel(doc.kind)}
      </Badge>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate text-[0.8125rem] text-foreground">{doc.title ?? doc.name}</span>
          {doc.state !== 'current' ? (
            <span className="inline-flex shrink-0 items-center gap-1 text-[0.625rem] text-muted-foreground" title={`판단 근거가 아닌 기록: ${DOCUMENT_STATE_LABEL[doc.state]}`}>
              <ArchiveIcon className="size-3" />
              {DOCUMENT_STATE_LABEL[doc.state]}
            </span>
          ) : null}
        </div>
        {doc.snippet ? (
          <div className="line-clamp-2">
            <SnippetText snippet={doc.snippet} />
          </div>
        ) : null}
      </div>
      {doc.created_session || showUpdated ? (
        <div className="hidden shrink-0 items-center gap-1 lg:flex">
          {doc.created_session ? <SessionBadge session={doc.created_session} label="생성" compact className="max-w-44" /> : null}
          {showUpdated && doc.updated_session ? (
            <SessionBadge session={doc.updated_session} label="수정" compact className="max-w-44" />
          ) : null}
        </div>
      ) : null}
      {doc.tags.length > 0 ? (
        <div className="hidden shrink-0 items-center gap-1 md:flex">
          {doc.tags.slice(0, 4).map((t) => (
            <LabelChip key={t} label={t} />
          ))}
          {doc.tags.length > 4 ? <span className="text-[0.625rem] text-muted-foreground">+{doc.tags.length - 4}</span> : null}
        </div>
      ) : null}
    </Link>
  )
}

function DocumentList({ filters }: { filters: DocumentFilters }) {
  const q = useDocuments(filters)
  const items = q.data?.items
  if (q.isPending) return <Loading />
  if (q.isError) return <QueryError error={q.error} onRetry={() => void q.refetch()} />
  if (!items || items.length === 0) {
    let text = '기록 문서가 없습니다. 에이전트가 agb doc sync로 올립니다.'
    if (filters.q) text = '검색 결과가 없습니다. 붙여 쓴 말은 중간을 찾지 못하니 단어를 줄여 다시 찾으세요.'
    else if (filters.kind.length + filters.state.length > 0) text = '조건에 맞는 기록 문서가 없습니다.'
    return <EmptyState>{text}</EmptyState>
  }
  return (
    <div className={cn(q.isPlaceholderData && 'opacity-70 transition-opacity')}>
      {items.map((d: RecordDocument) => (
        <DocumentRow key={`${d.project}/${d.name}`} doc={d} showProject={filters.project === null} />
      ))}
      {q.data.total > items.length ? (
        <div className="px-4 py-3 text-center text-[0.6875rem] text-muted-foreground">
          총 {q.data.total}건 중 {items.length}건 표시. 검색이나 필터로 범위를 좁히세요.
        </div>
      ) : null}
    </div>
  )
}

function SessionFilteredRecordList({
  project,
  session,
  kind,
  state,
  q,
}: {
  project: string | null
  session: string
  kind: readonly string[]
  state: readonly string[]
  q: string
}) {
  const includeArchived = state.includes('archived') || state.includes('superseded') ? true : undefined
  const records = useRecords(project, {
    session,
    kind: kind.length > 0 ? kind : undefined,
    include_archived: includeArchived,
    limit: 200,
  })

  if (project === null) {
    return <EmptyState>세션 필터는 사이드바에서 프로젝트를 선택한 뒤 사용할 수 있습니다.</EmptyState>
  }
  if (records.isPending) return <Loading />
  if (records.isError) return <QueryError error={records.error} onRetry={() => void records.refetch()} />

  const needle = q.trim().toLowerCase()
  const items = records.data.items.filter((rec) => {
    if (!needle) return true
    return (
      rec.title.toLowerCase().includes(needle) ||
      rec.name.toLowerCase().includes(needle) ||
      rec.tags.some((t) => t.toLowerCase().includes(needle))
    )
  })

  if (items.length === 0) {
    return <EmptyState>세션 {session} 조건에 맞는 기록 문서가 없습니다.</EmptyState>
  }

  return (
    <div className={cn(records.isPlaceholderData && 'opacity-70 transition-opacity')}>
      {items.map((rec) => (
        <DocumentRow key={`${rec.project}/${rec.name}`} doc={fromRecordSummary(rec)} showProject={false} />
      ))}
      {records.data.total > records.data.items.length ? (
        <div className="px-4 py-3 text-center text-[0.6875rem] text-muted-foreground">
          총 {records.data.total}건 중 {records.data.items.length}건 표시. 필터로 범위를 좁히세요.
        </div>
      ) : null}
    </div>
  )
}

export function DocumentsPage() {
  const { project } = useAppState()
  const [params, setParams] = useSearchParams()
  const kind = csv(params.get('kind'))
  const state = csv(params.get('state'))
  const q = params.get('q') ?? ''
  const session = params.get('session') ?? ''

  const update = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params)
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v)
      else next.delete(k)
    }
    setParams(next, { replace: true })
  }

  // 검색 입력은 300ms 뒤에 URL의 q로 옮긴다.
  const [search, setSearch] = useState(q)
  useEffect(() => {
    if (search.trim() === q.trim()) return
    const t = window.setTimeout(() => update({ q: search.trim() || null }), 300)
    return () => window.clearTimeout(t)
    // update와 q는 검색어가 바뀔 때만 다시 읽으면 된다.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [search])

  // 세션 필터 입력도 300ms 뒤에 URL의 session으로 옮긴다. URL이 외부에서 바뀌면 입력도 맞춘다.
  const [sessionInput, setSessionInput] = useState(session)
  const [syncedSession, setSyncedSession] = useState(session)
  if (session !== syncedSession) {
    setSyncedSession(session)
    setSessionInput(session)
  }
  useEffect(() => {
    if (sessionInput.trim() === session.trim()) return
    const t = window.setTimeout(() => update({ session: sessionInput.trim() || null }), 300)
    return () => window.clearTimeout(t)
    // update와 session은 세션 필터가 바뀔 때만 다시 읽으면 된다.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sessionInput])

  const toggle = (name: 'kind' | 'state', current: readonly string[]) => (v: string, on: boolean) => {
    const set = new Set(current)
    if (on) set.add(v)
    else set.delete(v)
    update({ [name]: [...set].join(',') || null })
  }

  const useSessionMode = session.trim() !== ''
  const filters: DocumentFilters = { project, q, kind, state }
  const docsQuery = useDocuments(filters, { enabled: !useSessionMode })
  const includeArchived = state.includes('archived') || state.includes('superseded') ? true : undefined
  const recordsQuery = useRecords(
    project,
    { session, kind: kind.length > 0 ? kind : undefined, include_archived: includeArchived, limit: 200 },
    { enabled: useSessionMode },
  )

  const total = useSessionMode ? recordsQuery.data?.total : docsQuery.data?.total
  const presentKinds = useSessionMode
    ? (recordsQuery.data?.items.map((d) => d.kind) ?? [])
    : (docsQuery.data?.items.map((d) => d.kind) ?? [])
  const kindOptions = documentKindOptions([...presentKinds, ...kind])
  const hasFilter = kind.length + state.length > 0 || q !== '' || session !== ''

  return (
    <>
      <PageHeader title="기록" meta={project ? <span className="font-mono text-foreground/80">{project}</span> : '전체 프로젝트'}>
        {total !== undefined ? <span className="text-[0.6875rem] tabular-nums text-muted-foreground">{total}건</span> : null}
      </PageHeader>

      <div className="flex shrink-0 flex-wrap items-center gap-1 border-b px-3 py-1.5">
        <div className="relative mr-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder="검색 (제목·태그·본문)" className="h-7 w-52 pl-7 text-xs" />
          {search ? (
            <button type="button" onClick={() => setSearch('')} className="absolute top-1/2 right-1.5 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground" aria-label="검색어 지우기">
              <XIcon className="size-3.5" />
            </button>
          ) : null}
        </div>
        <div className="relative mr-1">
          <TerminalIcon className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={sessionInput}
            onChange={(e) => setSessionInput(e.target.value)}
            placeholder={project ? '세션 필터 (id 또는 actor/id)' : '프로젝트 선택 후 세션 필터'}
            aria-label="세션 필터"
            disabled={project === null && session === ''}
            title={project === null ? '사이드바에서 프로젝트를 선택한 뒤 세션 필터를 사용할 수 있습니다.' : '세션 ID 또는 행위자/세션 ID로 기록 문서를 거릅니다.'}
            className="h-7 w-52 pl-7 pr-6 font-mono text-xs"
          />
          {sessionInput ? (
            <button
              type="button"
              onClick={() => {
                setSessionInput('')
                update({ session: null })
              }}
              className="absolute top-1/2 right-1.5 -translate-y-1/2 cursor-pointer text-muted-foreground hover:text-foreground"
              aria-label="세션 필터 지우기"
            >
              <XIcon className="size-3.5" />
            </button>
          ) : null}
        </div>
        <FilterMenu
          label="종류"
          icon={<FileTextIcon className="size-3.5 text-muted-foreground" />}
          values={kindOptions}
          selected={kind}
          onToggle={toggle('kind', kind)}
          render={(k: DocumentKind) => documentKindLabel(k)}
        />
        <FilterMenu
          label="상태"
          icon={<ArchiveIcon className="size-3.5 text-muted-foreground" />}
          values={DOCUMENT_STATES}
          selected={state}
          onToggle={toggle('state', state)}
          render={(s: DocumentState) => DOCUMENT_STATE_LABEL[s]}
        />
        <div className="ml-auto flex items-center gap-1">
          {hasFilter ? (
            <Button
              variant="ghost"
              size="xs"
              onClick={() => {
                setSearch('')
                setSessionInput('')
                setParams(new URLSearchParams(), { replace: true })
              }}
            >
              <XIcon />
              필터 지우기
            </Button>
          ) : null}
          <span className="px-1 text-[0.6875rem] text-muted-foreground">{q && !useSessionMode ? '관련도 순' : '최신 순'}</span>
        </div>
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto">
        {useSessionMode ? (
          <SessionFilteredRecordList
            key={`records|${project ?? '*'}|${params.toString()}`}
            project={project}
            session={session}
            kind={kind}
            state={state}
            q={q}
          />
        ) : (
          <DocumentList key={`${project ?? '*'}|${params.toString()}`} filters={filters} />
        )}
      </div>
    </>
  )
}
