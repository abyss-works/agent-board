import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type FormEvent, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiClient, ApiError, type FetchFn } from '@/api/client'
import { commitLookupQueryKey, useCommitLookup } from '@/api/queries'
import type { CommitAttribution, CommitLookupResponse } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'

interface QueryEntry {
  data: unknown
  error: unknown
  isPending: boolean
}

interface CommitsHarness {
  states: unknown[]
  cursor: number
  contexts: Map<unknown, unknown>
  searchParams: URLSearchParams
  queryClient: QueryClient
  startedKeys: Set<string>
  results: Map<string, QueryEntry>
  pendingPromises: Array<Promise<void>>
}

let activeHarness: CommitsHarness | null = null

vi.mock('react', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react')>()
  return {
    ...actual,
    useState<T>(initial: T | (() => T)) {
      if (!activeHarness) return actual.useState(initial)
      const harness = activeHarness
      const idx = harness.cursor++
      if (idx >= harness.states.length) {
        harness.states[idx] = typeof initial === 'function' ? (initial as () => T)() : initial
      }
      const setState = (next: T | ((prev: T) => T)) => {
        harness.states[idx] =
          typeof next === 'function' ? (next as (prev: T) => T)(harness.states[idx] as T) : next
      }
      return [harness.states[idx] as T, setState] as const
    },
    useContext<T>(ctx: React.Context<T>) {
      if (activeHarness && activeHarness.contexts.has(ctx)) {
        return activeHarness.contexts.get(ctx) as T
      }
      return actual.useContext(ctx)
    },
  }
})

vi.mock('react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-router')>()
  return {
    ...actual,
    useSearchParams() {
      if (!activeHarness) return actual.useSearchParams()
      const harness = activeHarness
      const setSearchParams = (
        nextInit: URLSearchParams | ((prev: URLSearchParams) => URLSearchParams),
      ) => {
        const next =
          typeof nextInit === 'function'
            ? nextInit(new URLSearchParams(harness.searchParams))
            : new URLSearchParams(nextInit)
        harness.searchParams = next
      }
      return [harness.searchParams, setSearchParams] as ReturnType<typeof actual.useSearchParams>
    },
  }
})

vi.mock('@tanstack/react-query', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-query')>()
  return {
    ...actual,
    useQuery(options: Parameters<typeof actual.useQuery>[0]) {
      if (!activeHarness) return actual.useQuery(options)
      const harness = activeHarness
      const enabled = options.enabled ?? true
      const keyStr = JSON.stringify(options.queryKey)
      if (enabled && !harness.startedKeys.has(keyStr) && typeof options.queryFn === 'function') {
        harness.startedKeys.add(keyStr)
        const queryFn = options.queryFn
        const run = harness.queryClient
          .fetchQuery({
            queryKey: options.queryKey,
            queryFn,
          })
          .then(
            (data) => {
              harness.results.set(keyStr, { data, error: null, isPending: false })
            },
            (error: unknown) => {
              harness.results.set(keyStr, { data: undefined, error, isPending: false })
            },
          )
        harness.pendingPromises.push(run)
      }
      const entry = harness.results.get(keyStr)
      const cached = harness.queryClient.getQueryData(options.queryKey)
      const data = entry ? entry.data : cached
      const error = entry ? entry.error : null
      const isPending = Boolean(enabled) && !entry && cached === undefined
      return {
        data,
        isPending,
        error,
        refetch: vi.fn(),
      } as unknown as ReturnType<typeof actual.useQuery>
    },
  }
})

import { CommitSearchForm, CommitsPage, type CommitSearchFormProps } from './commits-page'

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

function strictCommitFetch() {
  const calls: Array<{ url: string; method: string }> = []
  const fetchFn: FetchFn = async (input, init) => {
    const url = String(input)
    calls.push({ url, method: init?.method ?? 'GET' })
    const match = /^\/v1\/commits\/([^?]+)(?:\?.*)?$/.exec(url)
    const rawSha = match ? decodeURIComponent(match[1]) : ''
    if (!/^[0-9a-f]{7,40}$/.test(rawSha)) {
      return new Response(
        JSON.stringify({
          error: {
            code: 'validation_failed',
            message: '요청 값이 규칙에 맞지 않습니다.',
            details: [{ field: 'sha', message: '7~40자 소문자 16진수여야 합니다.' }],
          },
        }),
        { status: 422, headers: { 'content-type': 'application/json; charset=utf-8' } },
      )
    }
    const item = attributionFixture({
      sha: `${rawSha}${'0'.repeat(Math.max(0, 40 - rawSha.length))}`,
      subject: 'fix(web): 커밋 SHA 소문자 정규화 확인',
    })
    return new Response(JSON.stringify({ sha: rawSha, items: [item], total: 1 }), {
      status: 200,
      headers: { 'content-type': 'application/json; charset=utf-8' },
    })
  }
  return { calls, fetchFn }
}

function mountCommitsPage(initialEntry: string, fetchFn: FetchFn) {
  const queryIndex = initialEntry.indexOf('?')
  const initialQuery = queryIndex >= 0 ? initialEntry.slice(queryIndex + 1) : ''
  const testApi = new ApiClient(
    { baseUrl: '', token: 'token', actor: 'owner', sessionId: 'web-session', clientHost: 'web' },
    fetchFn,
  )
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, retryOnMount: false } } })
  const harness: CommitsHarness = {
    states: [],
    cursor: 0,
    contexts: new Map<unknown, unknown>([
      [ApiContext, testApi],
      [AppStateContext, defaultState],
    ]),
    searchParams: new URLSearchParams(initialQuery),
    queryClient,
    startedKeys: new Set<string>(),
    results: new Map<string, QueryEntry>(),
    pendingPromises: [],
  }

  const render = (): ReactElement => {
    harness.cursor = 0
    activeHarness = harness
    try {
      return CommitsPage()
    } finally {
      activeHarness = null
    }
  }

  const flush = async () => {
    while (harness.pendingPromises.length > 0) {
      const batch = harness.pendingPromises.splice(0)
      await Promise.all(batch)
    }
  }

  const renderStaticHtml = (): string => {
    const query = harness.searchParams.toString()
    const entry = query ? `/commits?${query}` : '/commits'
    return renderToStaticMarkup(
      <QueryClientProvider client={queryClient}>
        <AppStateContext.Provider value={defaultState}>
          <ApiContext.Provider value={testApi}>
            <MemoryRouter initialEntries={[entry]}>
              <CommitsPage />
            </MemoryRouter>
          </ApiContext.Provider>
        </AppStateContext.Provider>
      </QueryClientProvider>,
    )
  }

  return { harness, render, flush, renderStaticHtml }
}

afterEach(() => {
  activeHarness = null
})

describe('커밋 SHA 대소문자·공백 정규화', () => {
  it('commitLookupQueryKey는 SHA 대소문자와 앞뒤 공백, repo 공백을 정규화해 동일한 키를 반환한다', () => {
    expect(commitLookupQueryKey(' 059A05FB ', ' github.com/org/repo ')).toEqual(
      commitLookupQueryKey('059a05fb', 'github.com/org/repo'),
    )
    expect(commitLookupQueryKey(' 059A05FB ', ' github.com/org/repo ')).toEqual([
      'agb',
      'commit-lookup',
      '059a05fb',
      'github.com/org/repo',
    ])
    expect(commitLookupQueryKey('   ', '   ')).toEqual(['agb', 'commit-lookup', null, null])
  })

  it('useCommitLookup은 직접 전달된 대문자·공백 SHA와 repo도 정규화해 캐시 키와 API 호출에 사용한다', async () => {
    const { calls, fetchFn } = strictCommitFetch()
    const page = mountCommitsPage('/commits', fetchFn)
    function CommitLookupProbe({ sha, repo }: { sha: string | null; repo?: string | null }) {
      return useCommitLookup(sha, repo)
    }
    const probe = (sha: string | null, repo?: string | null) => {
      page.harness.cursor = 0
      activeHarness = page.harness
      try {
        return CommitLookupProbe({ sha, repo })
      } finally {
        activeHarness = null
      }
    }

    probe(' 059A05FB ', ' github.com/org/repo ')
    await page.flush()
    expect(calls).toEqual([{ url: '/v1/commits/059a05fb?repo=github.com%2Forg%2Frepo', method: 'GET' }])
    expect(page.harness.queryClient.getQueryData(commitLookupQueryKey('059a05fb', 'github.com/org/repo'))).toBeDefined()

    probe('123456', null)
    probe('059G05FB', null)
    await page.flush()
    expect(calls).toHaveLength(1)
  })

  it('대문자·앞뒤 공백 포함 SHA 제출 시 URL 쿼리 파라미터와 입력 초안을 소문자로 정규화하고 GET /v1/commits/059a05fb를 호출한다', async () => {
    const { calls, fetchFn } = strictCommitFetch()
    const page = mountCommitsPage('/commits', fetchFn)

    const initialTree = page.render()
    const initialForm = findElements(initialTree, (el) => el.type === CommitSearchForm)[0]
    expect(initialForm).toBeDefined()

    ;(initialForm.props as unknown as CommitSearchFormProps).onShaChange('  059A05FB  ')

    const typedTree = page.render()
    const typedForm = findElements(typedTree, (el) => el.type === CommitSearchForm)[0]
    const typedProps = typedForm.props as unknown as CommitSearchFormProps
    expect(typedProps.sha).toBe('  059A05FB  ')
    expect(typedProps.validationError).toBeNull()

    typedProps.onSubmit()
    expect(page.harness.searchParams.get('sha')).toBe('059a05fb')
    expect(page.harness.searchParams.toString()).toBe('sha=059a05fb')

    const submittedTree = page.render()
    const submittedForm = findElements(submittedTree, (el) => el.type === CommitSearchForm)[0]
    expect((submittedForm.props as unknown as CommitSearchFormProps).sha).toBe('059a05fb')

    await page.flush()
    expect(calls).toEqual([{ url: '/v1/commits/059a05fb', method: 'GET' }])

    const html = page.renderStaticHtml()
    expect(html).toContain('059a05f')
    expect(html).toContain('fix(web): 커밋 SHA 소문자 정규화 확인')
    expect(html).not.toContain('422')
  })

  it('이미 같은 소문자 SHA가 조회 중일 때 대문자·공백 SHA를 다시 제출해도 입력 초안이 소문자로 정리된다', async () => {
    const { calls, fetchFn } = strictCommitFetch()
    const page = mountCommitsPage('/commits?sha=059a05fb', fetchFn)

    const firstTree = page.render()
    await page.flush()
    const firstForm = findElements(firstTree, (el) => el.type === CommitSearchForm)[0]
    ;(firstForm.props as unknown as CommitSearchFormProps).onShaChange('  059A05FB  ')

    const editedTree = page.render()
    const editedForm = findElements(editedTree, (el) => el.type === CommitSearchForm)[0]
    ;(editedForm.props as unknown as CommitSearchFormProps).onSubmit()

    const afterTree = page.render()
    const afterForm = findElements(afterTree, (el) => el.type === CommitSearchForm)[0]
    expect((afterForm.props as unknown as CommitSearchFormProps).sha).toBe('059a05fb')
    expect(page.harness.searchParams.get('sha')).toBe('059a05fb')
    expect(calls).toEqual([{ url: '/v1/commits/059a05fb', method: 'GET' }])
  })

  it('/commits?sha=%20059A05FB%20 직접 URL 진입 시 GET /v1/commits/059a05fb를 호출하고 422 없이 결과를 렌더링한다', async () => {
    const { calls, fetchFn } = strictCommitFetch()
    const page = mountCommitsPage('/commits?sha=%20059A05FB%20', fetchFn)

    page.render()
    await page.flush()

    expect(calls).toEqual([{ url: '/v1/commits/059a05fb', method: 'GET' }])

    const html = page.renderStaticHtml()
    expect(html).toContain('value="059a05fb"')
    expect(html).toContain('059a05f')
    expect(html).toContain('fix(web): 커밋 SHA 소문자 정규화 확인')
    expect(html).toContain('APP-42')
    expect(html).not.toContain('422')
    expect(html).not.toContain('validation_failed')
  })

  it('잘못된 SHA(123456, 059G05FB)는 클라이언트에서 검증 오류를 표시하고 네트워크 요청을 보내지 않는다', async () => {
    for (const invalidSha of ['123456', '059G05FB']) {
      const { calls, fetchFn } = strictCommitFetch()
      const page = mountCommitsPage('/commits', fetchFn)

      const initialForm = findElements(page.render(), (el) => el.type === CommitSearchForm)[0]
      ;(initialForm.props as unknown as CommitSearchFormProps).onShaChange(invalidSha)

      const typedForm = findElements(page.render(), (el) => el.type === CommitSearchForm)[0]
      const typedProps = typedForm.props as unknown as CommitSearchFormProps
      expect(typedProps.validationError).toContain('7~40자의 16진수')

      typedProps.onSubmit()
      page.render()
      await page.flush()

      expect(calls).toHaveLength(0)
      const html = page.renderStaticHtml()
      expect(html).toContain('7~40자의 16진수')
    }
  })
})
