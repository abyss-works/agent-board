import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { ApiClient, ApiError } from '@/api/client'
import { issueSpansQueryKey } from '@/api/queries'
import { issueFixture, workSpanFixture } from '@/api/test-fixtures'
import type { Issue, Page, WorkSpan } from '@/api/types'
import { ApiContext } from '@/app/state'
import { IssueWorkSpansSection } from './issue-detail-page'

const api = new ApiClient({ baseUrl: '', token: 'token', actor: 'owner', sessionId: 'web-session', clientHost: 'web' }, () => {
  throw new Error('이슈 작업 구간 테스트가 네트워크 요청을 보냈습니다.')
})

async function renderSection(issue: Issue, spansPage?: Page<WorkSpan>, error?: Error): Promise<string> {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, retryOnMount: false } } })
  const key = issueSpansQueryKey(issue.key, { limit: 50 })
  if (spansPage) {
    client.setQueryData(key, spansPage)
  } else if (error) {
    await client.fetchQuery({ queryKey: key, queryFn: () => Promise.reject(error) }).catch(() => {})
  }
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <ApiContext.Provider value={api}>
        <MemoryRouter>
          <IssueWorkSpansSection issue={issue} />
        </MemoryRouter>
      </ApiContext.Provider>
    </QueryClientProvider>,
  )
}

describe('IssueWorkSpansSection', () => {
  it('이슈의 작업 구간·커밋 건수 배지와 타임라인 항목을 표시한다', async () => {
    const issue = issueFixture({
      key: 'DEMO-10',
      work_span_count: 2,
      git_commit_count: 3,
    })
    const spans = [
      workSpanFixture({
        id: 1,
        issue: 'DEMO-10',
        actor: 'claude',
        session_id: 'sess-issue-1',
        summary: 'API 타입 정의 완료',
      }),
    ]
    const html = await renderSection(issue, { items: spans, total: 2, limit: 50, offset: 0 })

    expect(html).toContain('작업 구간 · Git')
    expect(html).toContain('구간 2')
    expect(html).toContain('커밋 3')
    expect(html).toContain('API 타입 정의 완료')
    expect(html).toContain('claude/sess-issue-1')
  })

  it('work_span_count와 git_commit_count가 생략되어도 0으로 안전하게 표시한다', async () => {
    const issue = issueFixture({
      key: 'DEMO-11',
      work_span_count: undefined,
      git_commit_count: undefined,
    })
    const html = await renderSection(issue, { items: [], total: 0, limit: 50, offset: 0 })

    expect(html).toContain('구간 0')
    expect(html).toContain('커밋 0')
    expect(html).toContain('이 이슈에 기록된 작업 구간이 없습니다.')
  })

  it('SQLite 단독 모드(501) 오류 시 자연스러운 안내 상태를 보여 준다', async () => {
    const issue = issueFixture({ key: 'DEMO-12' })
    const err = new ApiError(501, 'not_implemented', 'PostgreSQL 전용')
    const html = await renderSection(issue, undefined, err)

    expect(html).toContain('PostgreSQL 저장소 전용 기능입니다')
  })
})
