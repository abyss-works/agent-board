import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { ApiClient } from '@/api/client'
import type { Epic, StageMilestone } from '@/api/context-types'
import { QUERY_ROOT } from '@/api/queries'
import { epicFixture } from '@/api/test-fixtures'
import type { Health, Page } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { milestoneIssuesPath } from '@/lib/milestones'
import { MilestoneCard, StagesPage } from './stages-page'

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
  throw new Error('에픽·마일스톤 테스트가 실제 HTTP 요청을 보냈습니다.')
})

function stageMilestoneFixture(overrides: Partial<StageMilestone> = {}): StageMilestone {
  return {
    id: 42,
    project: 'DEMO',
    name: 'v1.0 출시',
    description: '첫 정식 릴리즈',
    target_date: '2026-12-31',
    status: 'active',
    progress: { total: 4, done: 2 },
    ...overrides,
  }
}

interface RenderOptions {
  project?: string | null
  epics?: Epic[]
  milestones?: StageMilestone[]
  health?: Health
}

function renderStages({ project = 'DEMO', epics = [], milestones = [], health }: RenderOptions = {}): string {
  const client = new QueryClient()
  if (project !== null) {
    const epicPage: Page<Epic> = { items: epics, total: epics.length, limit: 200, offset: 0 }
    client.setQueryData([QUERY_ROOT, 'epics', project], epicPage)
    client.setQueryData([QUERY_ROOT, 'stage-milestones', project], { items: milestones })
  }
  if (health !== undefined) {
    client.setQueryData([QUERY_ROOT, 'health'], health)
  }

  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={{ ...defaultState, project }}>
        <ApiContext.Provider value={api}>
          <MemoryRouter initialEntries={['/stages']}>
            <StagesPage />
          </MemoryRouter>
        </ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>,
  )
}

describe('StagesPage', () => {
  it('프로젝트가 선택되면 새 마일스톤 버튼을 표시하고, 미선택이면 숨긴다', () => {
    const selectedHtml = renderStages({ project: 'DEMO' })
    expect(selectedHtml).toContain('새 마일스톤')

    const unselectedHtml = renderStages({ project: null })
    expect(unselectedHtml).not.toContain('새 마일스톤')
  })

  it('마일스톤 카드 이름이 이슈 목록 링크로 연결되고 수정·삭제 트리거를 제공한다', () => {
    const milestone = stageMilestoneFixture({ id: 77, name: 'v2.0 마일스톤', status: 'planned' })
    const html = renderStages({
      epics: [epicFixture({ key: 'DEMO-E1', title: '핵심 에픽' })],
      milestones: [milestone],
      health: { status: 'ok', version: '0.1.0', api_version: 1, milestone_target_dates: true },
    })

    expect(html).toContain('href="/epics/DEMO-E1"')
    expect(html).toContain(`href="${milestoneIssuesPath(77)}"`)
    expect(html).toContain('v2.0 마일스톤')
    expect(html).toContain('aria-label="v2.0 마일스톤 수정"')
    expect(html).toContain('aria-label="v2.0 마일스톤 삭제"')
    expect(html).toContain('목표 2026-12-31')
  })

  it('health.milestone_target_dates가 false이거나 미지정이면 목표일을 숨긴다', () => {
    const milestone = stageMilestoneFixture({ id: 88, name: '목표일 숨김 확인', target_date: '2026-12-31' })

    const falseHtml = renderStages({
      milestones: [milestone],
      health: { status: 'ok', version: '0.1.0', api_version: 1, milestone_target_dates: false },
    })
    expect(falseHtml).not.toContain('목표 2026-12-31')

    const undefinedHtml = renderStages({
      milestones: [milestone],
    })
    expect(undefinedHtml).not.toContain('목표 2026-12-31')
  })

  it('MilestoneCard의 수정·삭제 버튼이 상태별로 변환된 Milestone과 함께 콜백을 호출한다', () => {
    const onEdit = vi.fn()
    const onDelete = vi.fn()
    const onAdvance = vi.fn()

    for (const [stageStatus, expectedStatus] of [
      ['planned', 'open'],
      ['active', 'open'],
      ['closed', 'closed'],
      ['deleted', 'deleted'],
    ] as const) {
      const milestone = stageMilestoneFixture({ id: 91, name: `트리거-${stageStatus}`, status: stageStatus })
      const tree = MilestoneCard({
        m: milestone,
        next: 'closed',
        nextLabel: '완료로',
        showTargetDate: true,
        stagePending: false,
        onAdvance,
        onEdit,
        onDelete,
      })

      const editBtns = findElements(tree, (el) => el.props['aria-label'] === `트리거-${stageStatus} 수정`)
      expect(editBtns).toHaveLength(1)
      ;(editBtns[0].props.onClick as () => void)()
      expect(onEdit).toHaveBeenLastCalledWith(expect.objectContaining({ id: 91, name: `트리거-${stageStatus}`, status: expectedStatus }))

      const deleteBtns = findElements(tree, (el) => el.props['aria-label'] === `트리거-${stageStatus} 삭제`)
      expect(deleteBtns).toHaveLength(1)
      ;(deleteBtns[0].props.onClick as () => void)()
      expect(onDelete).toHaveBeenLastCalledWith(expect.objectContaining({ id: 91, name: `트리거-${stageStatus}`, status: expectedStatus }))
    }

    expect(onEdit).toHaveBeenCalledTimes(4)
    expect(onDelete).toHaveBeenCalledTimes(4)
  })
})
