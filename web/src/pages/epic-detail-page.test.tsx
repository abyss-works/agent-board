import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { ApiClient, ApiError } from '@/api/client'
import { epicQueryKey } from '@/api/context-queries'
import type { Epic } from '@/api/context-types'
import { QUERY_ROOT, epicSpansQueryKey } from '@/api/queries'
import { epicFixture, epicWorkSpanFixture, workSpanGitCommitFixture, workSpanGitRangeFixture } from '@/api/test-fixtures'
import type { EpicWorkSpan, Page } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { EpicDetailContent } from './epic-detail-page'
import { StagesPage } from './stages-page'

const defaultState: AppState = {
  token: 'token',
  actor: 'owner',
  project: 'DEMO',
  sessionId: 'web-session',
  authNotice: null,
  login: () => {},
  logout: () => {},
  selectActor: () => {},
  selectProject: () => {},
}

const api = new ApiClient({ baseUrl: '', token: 'token', actor: 'owner', sessionId: 'web-session', clientHost: 'web' }, () => {
  throw new Error('에픽 상세 테스트가 네트워크 요청을 보냈습니다.')
})

describe('EpicDetailContent', () => {
  it('에픽 메타와 소속 이슈 롤업 작업 구간·Git 타임라인을 렌더링한다', () => {
    const client = new QueryClient()
    const epic = epicFixture({
      key: 'DEMO-E1',
      project: 'DEMO',
      title: '작업 구간 통합 에픽',
      description: '이슈별 작업 구간을 에픽 단위로 모아 봅니다.',
      status: 'open',
      source_issue_key: 'DEMO-1',
    })
    const spans: EpicWorkSpan[] = [
      epicWorkSpanFixture({
        id: 1,
        issue: 'DEMO-2',
        issue_key: 'DEMO-2',
        issue_title: '웹 타임라인 구현',
        actor: 'claude',
        session_id: 'sess-epic-1',
        summary: '에픽 상세 화면 추가',
        git_ranges: [
          workSpanGitRangeFixture({
            repo_id: 'github.com/example/demo',
            branch: 'feat/epic-detail',
            commit_count: 2,
            commits: [
              workSpanGitCommitFixture({
                sha: 'abcdef1234567890abcdef1234567890abcdef12',
                subject: 'feat: 에픽 상세 페이지 추가',
                files_changed: 3,
              }),
            ],
          }),
        ],
      }),
    ]

    client.setQueryData(epicQueryKey('DEMO-E1'), epic)
    client.setQueryData(epicSpansQueryKey('DEMO-E1', { limit: 100 }), {
      items: spans,
      total: 1,
      limit: 100,
      offset: 0,
    } satisfies Page<EpicWorkSpan>)

    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/epics/DEMO-E1']}>
              <EpicDetailContent epicKey="DEMO-E1" />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )

    expect(html).toContain('DEMO-E1')
    expect(html).toContain('작업 구간 통합 에픽')
    expect(html).toContain('이슈별 작업 구간을 에픽 단위로 모아 봅니다.')
    expect(html).toContain('href="/issues/DEMO-1"')
    expect(html).toContain('구간 1')
    expect(html).toContain('커밋 2')
    expect(html).toContain('DEMO-2')
    expect(html).toContain('웹 타임라인 구현')
    expect(html).toContain('href="/issues/DEMO-2"')
    expect(html).toContain('에픽 상세 화면 추가')
    expect(html).toContain('feat: 에픽 상세 페이지 추가')
  })

  it('에픽을 찾지 못하면 오류 상태와 목록 링크를 표시한다', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, retryOnMount: false } } })
    const key = epicQueryKey('DEMO-E999')
    await client
      .fetchQuery({
        queryKey: key,
        queryFn: () => Promise.reject(new ApiError(404, 'not_found', '에픽이 없습니다.')),
      })
      .catch(() => {})

    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/epics/DEMO-E999']}>
              <EpicDetailContent epicKey="DEMO-E999" />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )

    expect(html).toContain('찾을 수 없습니다')
    expect(html).toContain('href="/stages"')
  })
})

describe('StagesPage 에픽 링크', () => {
  it('에픽 목록의 각 행이 /epics/:key 상세 페이지로 연결된다', () => {
    const client = new QueryClient()
    const epics: Page<Epic> = {
      items: [epicFixture({ key: 'DEMO-E5', title: '링크 확인 에픽' })],
      total: 1,
      limit: 200,
      offset: 0,
    }
    client.setQueryData([QUERY_ROOT, 'epics', 'DEMO'], epics)
    client.setQueryData([QUERY_ROOT, 'stage-milestones', 'DEMO'], { items: [] })

    const html = renderToStaticMarkup(
      <QueryClientProvider client={client}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={api}>
            <MemoryRouter initialEntries={['/stages']}>
              <StagesPage />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )

    expect(html).toContain('href="/epics/DEMO-E5"')
    expect(html).toContain('링크 확인 에픽')
  })
})
