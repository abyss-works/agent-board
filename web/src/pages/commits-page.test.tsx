import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type FormEvent, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { ApiClient, ApiError } from '@/api/client'
import { commitLookupQueryKey } from '@/api/queries'
import type { CommitAttribution, CommitLookupResponse } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { CommitSearchForm, CommitsPage } from './commits-page'

const defaultState: AppState = {
  token: 'token',
  actor: 'owner',
  project: 'APP',
  sessionId: 'web-session',
  authNotice: null,
  login: () => {},
  logout: () => {},
  selectActor: () => {},
  selectProject: () => {},
}

const api = new ApiClient({ baseUrl: '', token: 'token', actor: 'owner', sessionId: 'web-session', clientHost: 'web' }, () => {
  throw new Error('커밋 역조회 화면이 실제 HTTP 요청을 보냈습니다.')
})

function attributionFixture(overrides: Partial<CommitAttribution> = {}): CommitAttribution {
  return {
    sha: 'abcdef1234567890abcdef1234567890abcdef12',
    subject: 'feat(api): 커밋 역조회 응답 정렬',
    files_changed: 4,
    committed_at: '2026-12-07T06:30:00.000Z',
    matched_by: 'commit',
    repo_id: 'github.com/example/app',
    branch: 'feat/commit-lookup',
    kind: 'work',
    range_id: 101,
    span_id: 55,
    issue: 'APP-42',
    epic_key: 'APP-E3',
    actor: 'worker-a',
    session_id: 'sess-alpha-1',
    client_host: 'build-box',
    model: 'model-v2',
    span_started_at: '2026-12-07T06:00:00.000Z',
    span_ended_at: '2026-12-07T07:00:00.000Z',
    span_outcome: 'completed',
    ...overrides,
  }
}

function findElements(
  node: unknown,
  predicate: (el: ReactElement<Record<string, unknown>>) => boolean,
): Array<ReactElement<Record<string, unknown>>> {
  const out: Array<ReactElement<Record<string, unknown>>> = []
  const visit = (n: unknown) => {
    if (Array.isArray(n)) {
      for (const item of n) visit(item)
      return
    }
    if (!isValidElement(n)) return
    const el = n as ReactElement<Record<string, unknown>>
    if (predicate(el)) out.push(el)
    if (el.props.children !== undefined) visit(el.props.children)
  }
  visit(node)
  return out
}

interface RenderOptions {
  initialEntry?: string
  sha?: string
  repo?: string | null
  response?: CommitLookupResponse
  error?: unknown
}

async function renderCommits({ initialEntry = '/commits', sha, repo = null, response, error }: RenderOptions = {}): Promise<string> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, retryOnMount: false } } })
  if (sha && response) {
    client.setQueryData(commitLookupQueryKey(sha, repo), response)
  }
  if (sha && error) {
    await client
      .fetchQuery({
        queryKey: commitLookupQueryKey(sha, repo),
        queryFn: () => Promise.reject(error),
      })
      .catch(() => {})
  }

  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={defaultState}>
        <ApiContext.Provider value={api}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <CommitsPage />
          </MemoryRouter>
        </ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>,
  )
}

describe('Git 커밋 역조회 화면', () => {
  it('7자 미만이거나 16진수가 아닌 SHA 입력 시 안내 문구를 표시하고 API를 호출하지 않는다', async () => {
    const shortHtml = await renderCommits({ initialEntry: '/commits?sha=abc123' })
    expect(shortHtml).toContain('7~40자의 16진수')

    const nonHexHtml = await renderCommits({ initialEntry: '/commits?sha=zzzzzzz' })
    expect(nonHexHtml).toContain('7~40자의 16진수')
  })

  it('유효한 SHA 조회 결과가 비어 있으면 결과 없음 안내를 표시한다', async () => {
    const html = await renderCommits({
      initialEntry: '/commits?sha=1234567',
      sha: '1234567',
      response: { sha: '1234567', items: [], total: 0 },
    })

    expect(html).toContain('일치하는 커밋 귀속 기록이 없습니다')
  })

  it('귀속 항목의 SHA·제목·파일 수·저장소·브랜치·종류·이슈/에픽 링크·세션·모델·호스트·상태·KST 시각을 렌더링한다', async () => {
    const item = attributionFixture()
    const mergedItem = attributionFixture({
      sha: 'fedcba9876543210fedcba9876543210fedcba98',
      subject: 'merge: release branch',
      files_changed: 12,
      kind: 'merged',
      epic_key: null,
      span_outcome: 'handed_off',
    })

    const html = await renderCommits({
      initialEntry: '/commits?sha=abcdef1',
      sha: 'abcdef1',
      response: { sha: 'abcdef1', items: [item, mergedItem], total: 2 },
    })

    expect(html).toContain('abcdef1')
    expect(html).toContain(`title="${item.sha}"`)
    expect(html).toContain('feat(api): 커밋 역조회 응답 정렬')
    expect(html).toContain('4파일')
    expect(html).toContain('github.com/example/app')
    expect(html).toContain('feat/commit-lookup')
    expect(html).toContain('>작업</span>')
    expect(html).toContain('>병합</span>')
    expect(html).toContain('href="/issues/APP-42"')
    expect(html).toContain('href="/epics/APP-E3"')
    expect(html).toContain('worker-a')
    expect(html).toContain('sess-alpha-1')
    expect(html).toContain('model-v2')
    expect(html).toContain('build-box')
    expect(html).toContain('>완료</span>')
    expect(html).toContain('>인계</span>')
    // committed_at 2026-12-07T06:30:00Z -> 2026-12-07 15:30:00 KST
    expect(html).toContain('2026-12-07 15:30:00')
  })

  it('repo 필터를 쿼리와 검색 폼에 전달한다', async () => {
    const item = attributionFixture({ repo_id: 'github.com/example/core' })
    const html = await renderCommits({
      initialEntry: '/commits?sha=abcdef1&repo=github.com%2Fexample%2Fcore',
      sha: 'abcdef1',
      repo: 'github.com/example/core',
      response: { sha: 'abcdef1', items: [item], total: 1 },
    })

    expect(html).toContain('github.com/example/core')
    expect(html).toContain('value="github.com/example/core"')

    const onSubmit = vi.fn()
    const tree = CommitSearchForm({
      sha: 'abcdef1',
      repo: 'github.com/example/core',
      validationError: null,
      onShaChange: () => {},
      onRepoChange: () => {},
      onSubmit,
    })
    const forms = findElements(tree, (el) => el.type === 'form')
    expect(forms).toHaveLength(1)
    const preventDefault = vi.fn()
    ;(forms[0].props.onSubmit as (e: FormEvent) => void)({ preventDefault } as unknown as FormEvent)
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(onSubmit).toHaveBeenCalledTimes(1)
  })

  it('SQLite 501 등 API 오류 발생 시 QueryError를 표시한다', async () => {
    const err = new ApiError(501, 'not_implemented', '커밋 역조회 API는 PostgreSQL 저장소에서만 지원합니다.', [
      { reason: 'postgres_required', message: 'PostgreSQL 백엔드가 필요합니다.' },
    ])
    const html = await renderCommits({
      initialEntry: '/commits?sha=abcdef1',
      sha: 'abcdef1',
      error: err,
    })

    expect(html).toContain('오류 501 (not_implemented)')
    expect(html).toContain('PostgreSQL 저장소에서만 지원합니다')
  })
})
