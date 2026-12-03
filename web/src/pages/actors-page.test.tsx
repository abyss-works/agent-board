import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { ApiClient, ApiError } from '@/api/client'
import { actorsQueryKey } from '@/api/queries'
import { actorFixture } from '@/api/test-fixtures'
import type { Actor } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { ActorErrorAlert, ActorTable, ActorsPage } from './actors-page'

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
  throw new Error('행위자 관리 화면이 실제 HTTP 요청을 보냈습니다.')
})

function renderActors({
  items,
  includeInactive = false,
  initialEntry = '/actors',
}: {
  items: Actor[]
  includeInactive?: boolean
  initialEntry?: string
}): string {
  const client = new QueryClient()
  client.setQueryData(actorsQueryKey(includeInactive), { items })
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={defaultState}>
        <ApiContext.Provider value={api}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <ActorsPage />
          </MemoryRouter>
        </ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>,
  )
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

describe('액터 레지스트리 관리 화면', () => {
  it('등록 폼, 비활성 포함 토글, 활성/비활성 행과 본인·system 보호 상태를 표시한다', () => {
    const items: Actor[] = [
      actorFixture({ id: 'system', kind: 'agent', active: true }),
      actorFixture({ id: 'alice', kind: 'user', active: true }),
      actorFixture({ id: 'claude', kind: 'agent', active: true }),
      actorFixture({ id: 'codex', kind: 'agent', active: false }),
    ]

    const html = renderActors({
      items,
      includeInactive: true,
      initialEntry: '/actors?include_inactive=true',
    })

    expect(html).toContain('행위자 등록')
    expect(html).toContain('비활성 포함')
    expect(html).toContain('aria-pressed="true"')
    expect(html).toContain('시스템 · 보호됨')
    expect(html).toContain('본인 · 보호됨')
    expect(html).toContain('aria-label="claude 비활성화"')
    expect(html).toContain('aria-label="codex 활성화"')
    expect(html).not.toContain('aria-label="alice 비활성화"')
    expect(html).not.toContain('aria-label="system 비활성화"')
    expect(html).toContain('>활성</span>')
    expect(html).toContain('>비활성</span>')
  })

  it('ActorTable의 활성·비활성 토글 버튼이 올바른 actor와 다음 active 값을 전달한다', () => {
    const onToggle = vi.fn()
    const items: Actor[] = [
      actorFixture({ id: 'system', kind: 'agent', active: true }),
      actorFixture({ id: 'alice', kind: 'user', active: true }),
      actorFixture({ id: 'claude', kind: 'agent', active: true }),
      actorFixture({ id: 'codex', kind: 'agent', active: false }),
    ]

    const tree = ActorTable({
      items,
      currentActor: 'alice',
      pendingActorId: null,
      onToggle,
    })

    const deactivateBtn = findElements(tree, (el) => el.props['aria-label'] === 'claude 비활성화')
    const activateBtn = findElements(tree, (el) => el.props['aria-label'] === 'codex 활성화')
    expect(deactivateBtn).toHaveLength(1)
    expect(activateBtn).toHaveLength(1)
    ;(deactivateBtn[0].props.onClick as () => void)()
    ;(activateBtn[0].props.onClick as () => void)()
    expect(onToggle).toHaveBeenNthCalledWith(1, items[2], false)
    expect(onToggle).toHaveBeenNthCalledWith(2, items[3], true)
  })

  it('409 duplicate_key, 409 protected, 403, 422 오류를 명확한 경고 배너로 표시한다', () => {
    const dupHtml = renderToStaticMarkup(
      <ActorErrorAlert
        error={
          new ApiError(409, 'conflict', '이미 등록된 행위자 ID입니다.', [
            { field: 'id', reason: 'duplicate_key', message: '같은 ID의 행위자가 이미 등록되어 있습니다.' },
          ])
        }
      />,
    )
    expect(dupHtml).toContain('role="alert"')
    expect(dupHtml).toContain('이미 등록된 행위자 ID입니다.')

    const protectedHtml = renderToStaticMarkup(
      <ActorErrorAlert
        error={
          new ApiError(409, 'conflict', '보호된 행위자는 비활성화할 수 없습니다.', [
            { field: 'actor', reason: 'protected', message: '호출자 본인과 system 행위자는 비활성화할 수 없습니다.' },
          ])
        }
      />,
    )
    expect(protectedHtml).toContain('호출자 본인과 system 행위자는 비활성화할 수 없습니다.')

    const forbiddenHtml = renderToStaticMarkup(
      <ActorErrorAlert
        error={
          new ApiError(403, 'forbidden', '사용자 행위자만 호출할 수 있습니다.', [
            { reason: 'user_only', message: '행위자 토큰으로는 호출할 수 없는 경로입니다.' },
          ])
        }
      />,
    )
    expect(forbiddenHtml).toContain('사용자 행위자만 호출할 수 있습니다.')

    const validationHtml = renderToStaticMarkup(
      <ActorErrorAlert
        error={
          new ApiError(422, 'validation_failed', '요청 값이 규칙에 맞지 않습니다.', [
            { field: 'id', message: '행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다.' },
          ])
        }
      />,
    )
    expect(validationHtml).toContain('영문 소문자와 숫자 1~32자')
  })
})
