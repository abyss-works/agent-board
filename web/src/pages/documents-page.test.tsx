import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter, Route, Routes } from 'react-router'
import { describe, expect, it } from 'vitest'
import { ApiClient } from '@/api/client'
import { QUERY_ROOT, recordsQueryKey } from '@/api/queries'
import { recordSummaryFixture, sessionSummaryFixture } from '@/api/test-fixtures'
import type { Page, RecordDocument, RecordSummary } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { DocumentPage } from './document-page'
import { DocumentsPage } from './documents-page'
import { IssueAttributionSection } from './issue-detail-page'
import { SpecHistoryPage, SpecsPage } from './specs-page'
import type { Issue } from '@/api/types'
import type { SpecDocument, SpecRevision, SpecSummary } from '@/api/context-types'
import { issueSummary } from '@/api/test-fixtures'

const defaultState: AppState = {
  token: 'token',
  actor: 'alice',
  project: 'DEMO',
  sessionId: 'web-session',
  authNotice: null,
  login: () => {},
  logout: () => {},
  selectActor: () => {},
  selectProject: () => {},
}

const api = new ApiClient({ baseUrl: '', token: 'token', actor: 'alice', sessionId: 'web-session', clientHost: 'web' }, () => {
  throw new Error('테스트에서 실제 HTTP 요청이 발생했습니다.')
})

describe('기록·스펙·이슈 상세 세션 귀속 UI', () => {
  it('DocumentsPage는 세션 필터(?session=)가 있으면 해당 프로젝트 records 목록과 생성·수정 세션을 표시한다', () => {
    const client = new QueryClient()
    const createdSess = sessionSummaryFixture({ id: 5, actor: 'claude', session_id: 'sess-doc-1', host: 'devbox', user_id: 'alice' })
    const updatedSess = sessionSummaryFixture({ id: 6, actor: 'codex', session_id: 'sess-doc-2', host: 'buildbox', user_id: 'bob', stale: true })
    const page: Page<RecordSummary> = {
      items: [
        recordSummaryFixture({
          project: 'DEMO',
          name: '2026-12-03-1000-decision-cache.md',
          title: '캐시 전략 결정',
          created_session: createdSess,
          updated_session: updatedSess,
        }),
      ],
      total: 1,
      limit: 200,
      offset: 0,
    }
    client.setQueryData(recordsQueryKey('DEMO', { session: 'claude/sess-doc-1', limit: 200 }), page)

    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/documents?session=claude%2Fsess-doc-1']}>
              <DocumentsPage />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )

    expect(html).toContain('aria-label="세션 필터"')
    expect(html).toContain('캐시 전략 결정')
    expect(html).toContain('claude/sess-doc-1')
    expect(html).toContain('codex/sess-doc-2')
    expect(html).toContain('멈춤')
  })

  it('DocumentsPage는 전체 프로젝트 상태에서 세션 필터가 지정되면 프로젝트 선택 안내를 표시한다', () => {
    const client = new QueryClient()
    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={{ ...defaultState, project: null }}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/documents?session=sess-1']}>
              <DocumentsPage />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )
    expect(html).toContain('프로젝트를 선택한 뒤 사용할 수 있습니다')
  })

  it('DocumentPage는 생성·수정 세션의 호스트와 지시 사용자를 메타 패널에 표시한다', () => {
    const client = new QueryClient()
    const doc: RecordDocument = {
      project: 'DEMO',
      name: '2026-12-03-1000-decision-cache.md',
      kind: 'decision',
      date: '2026-12-03',
      title: '캐시 전략 결정',
      tags: ['cache'],
      state: 'current',
      archived: false,
      imported: false,
      supersedes: [],
      superseded_by: [],
      related: [],
      issues: ['DEMO-1'],
      sha256: 'abcdef0123456789',
      size: 128,
      content: '# 캐시 전략 결정\n\n내용',
      created_at: '2026-12-03T10:00:00.000Z',
      created_by: 'claude',
      updated_at: '2026-12-03T11:00:00.000Z',
      updated_by: 'codex',
      created_session: sessionSummaryFixture({ id: 1, actor: 'claude', session_id: 'sess-c', host: 'host-c', user_id: 'alice' }),
      updated_session: sessionSummaryFixture({ id: 2, actor: 'codex', session_id: 'sess-u', host: 'host-u', user_id: 'bob', stale: true }),
    }
    client.setQueryData([QUERY_ROOT, 'document', 'DEMO', doc.name], doc)

    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={[`/documents/DEMO/${encodeURIComponent(doc.name)}`]}>
              <Routes>
                <Route path="/documents/:project/:name" element={<DocumentPage />} />
              </Routes>
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )

    expect(html).toContain('생성 세션')
    expect(html).toContain('claude/sess-c')
    expect(html).toContain('호스트 host-c')
    expect(html).toContain('지시 alice')
    expect(html).toContain('수정 세션')
    expect(html).toContain('codex/sess-u')
    expect(html).toContain('호스트 host-u')
    expect(html).toContain('지시 bob')
  })

  it('SpecsPage와 SpecHistoryPage는 생성·수정 세션과 개정 세션 메타를 표시한다', () => {
    const client = new QueryClient()
    const createdSess = sessionSummaryFixture({ id: 10, actor: 'claude', session_id: 'sess-spec-c', host: 'devbox', user_id: 'alice' })
    const updatedSess = sessionSummaryFixture({ id: 11, actor: 'codex', session_id: 'sess-spec-u', host: 'runner', user_id: 'bob' })
    const specList: Page<SpecSummary> = {
      items: [
        {
          project: 'DEMO',
          slug: 'api-contract',
          kind: 'spec',
          title: 'API 계약',
          current_revision_no: 2,
          archived: false,
          updated_at: '2026-12-03T10:00:00.000Z',
          updated_by: 'codex',
          created_session: createdSess,
          updated_session: updatedSess,
        },
      ],
      total: 1,
      limit: 200,
      offset: 0,
    }
    client.setQueryData([QUERY_ROOT, 'specs', 'DEMO'], specList)

    const listHtml = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/specs']}>
              <SpecsPage />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )
    expect(listHtml).toContain('claude/sess-spec-c')
    expect(listHtml).toContain('codex/sess-spec-u')

    const specDoc: SpecDocument = {
      ...specList.items[0],
      content: '# API 계약',
    }
    const revs: { items: SpecRevision[] } = {
      items: [
        {
          id: 2,
          revision_no: 2,
          title: 'API 계약',
          content: '# API 계약 v2',
          sha256: 'abc',
          size_bytes: 12,
          change_summary: '세션 필드 추가',
          created_at: '2026-12-03T10:00:00.000Z',
          created_by: 'codex',
          session_id: 'sess-spec-u',
          client_host: 'runner',
          user_id: 'bob',
        },
      ],
    }
    client.setQueryData([QUERY_ROOT, 'spec', 'DEMO', 'api-contract'], specDoc)
    client.setQueryData([QUERY_ROOT, 'spec-revisions', 'DEMO', 'api-contract'], revs)

    const histHtml = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/specs/DEMO/api-contract']}>
              <Routes>
                <Route path="/specs/:project/:slug" element={<SpecHistoryPage />} />
              </Routes>
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )
    expect(histHtml).toContain('claude/sess-spec-c')
    expect(histHtml).toContain('codex/sess-spec-u')
    expect(histHtml).toContain('sess-spec-u · runner')
    expect(histHtml).toContain('지시 bob')
  })

  it('IssueAttributionSection은 생성·점유·최근 작업·완료 세션과 호스트·지시 사용자·stale 상태를 모두 표시한다', () => {
    const issue: Issue = {
      ...issueSummary({
        key: 'DEMO-99',
        project: 'DEMO',
        created_session: sessionSummaryFixture({ id: 1, actor: 'alice', session_id: 'web-create', host: 'web', user_id: 'alice' }),
        claimed_session: sessionSummaryFixture({ id: 2, actor: 'claude', session_id: 'sess-claim', host: 'dev-a', user_id: 'alice', stale: true }),
        last_worked_session: sessionSummaryFixture({ id: 3, actor: 'codex', session_id: 'sess-work', host: 'dev-b', user_id: 'bob' }),
        completed_session: sessionSummaryFixture({ id: 4, actor: 'codex', session_id: 'sess-done', host: 'dev-b', user_id: 'bob' }),
      }),
      body: '본문',
    }
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <IssueAttributionSection issue={issue} />
      </MemoryRouter>,
    )
    expect(html).toContain('세션 귀속')
    expect(html).toContain('점유')
    expect(html).toContain('claude/sess-claim')
    expect(html).toContain('멈춤')
    expect(html).toContain('호스트 dev-a')
    expect(html).toContain('최근 작업')
    expect(html).toContain('codex/sess-work')
    expect(html).toContain('완료')
    expect(html).toContain('codex/sess-done')
    expect(html).toContain('생성')
    expect(html).toContain('alice/web-create')
    expect(html).toContain('지시 bob')
  })
})
