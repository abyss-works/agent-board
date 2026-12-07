import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiClient, NetworkError } from '@/api/client'
import { QUERY_ROOT } from '@/api/queries'
import type { Actor, Page, Project } from '@/api/types'
import { connection } from '@/app/connection'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { ConnectionStatus, ProjectMenuActions, Sidebar } from './sidebar'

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
  throw new Error('사이드바 테스트가 실제 HTTP 요청을 보냈습니다.')
})

function renderSidebar(project: string | null = 'DEMO'): string {
  vi.stubGlobal('window', { location: { host: 'localhost:8420' } })
  const client = new QueryClient()
  const projects: Page<Project> = {
    items: [
      {
        key: 'DEMO',
        name: '데모 프로젝트',
        status: 'active',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
        created_by: 'owner',
        updated_by: 'owner',
      },
    ],
    total: 1,
    limit: 200,
    offset: 0,
  }
  const actors: Page<Actor> = {
    items: [],
    total: 0,
    limit: 200,
    offset: 0,
  }
  client.setQueryData([QUERY_ROOT, 'projects'], projects)
  client.setQueryData([QUERY_ROOT, 'actors'], actors)

  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={{ ...defaultState, project }}>
        <ApiContext.Provider value={api}>
          <MemoryRouter initialEntries={['/overview']}>
            <Sidebar />
          </MemoryRouter>
        </ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>,
  )
}

afterEach(() => {
  connection.reset()
  vi.unstubAllGlobals()
})

describe('ConnectionStatus', () => {
  it('스트림 연결 상태에 따라 실시간 연결 문구와 점 색상을 표시한다', () => {
    connection.reset()
    const idleHtml = renderToStaticMarkup(<ConnectionStatus />)
    expect(idleHtml).toContain('실시간 연결 중')
    expect(idleHtml).toContain('bg-sky-400')
    expect(idleHtml).not.toContain('초마다 갱신')

    connection.markStreamConnecting()
    const connectingHtml = renderToStaticMarkup(<ConnectionStatus />)
    expect(connectingHtml).toContain('실시간 연결 중')
    expect(connectingHtml).toContain('bg-sky-400')

    connection.markStreamConnected()
    const connectedHtml = renderToStaticMarkup(<ConnectionStatus />)
    expect(connectedHtml).toContain('실시간 연결')
    expect(connectedHtml).not.toContain('실시간 연결 중')
    expect(connectedHtml).toContain('bg-emerald-400')
    expect(connectedHtml).toContain('tabular-nums')

    connection.markStreamReconnecting()
    const reconnectingHtml = renderToStaticMarkup(<ConnectionStatus />)
    expect(reconnectingHtml).toContain('다시 연결 중')
    expect(reconnectingHtml).toContain('bg-amber-400')
  })

  it('전역 연결 오류가 있으면 오류 문구를 표시한다', () => {
    connection.markStreamReconnecting(new NetworkError())
    const html = renderToStaticMarkup(<ConnectionStatus />)
    expect(html).toContain('bg-rose-400')
    expect(html).toContain('네트워크 오류')
  })
})

describe('Sidebar', () => {
  it('/stages는 단축키 5번 에픽·마일스톤으로 한 번만 노출하고 /milestones 링크를 두지 않는다', () => {
    const html = renderSidebar()
    const stageLinks = html.match(/href="\/stages"/g) ?? []
    expect(stageLinks).toHaveLength(1)
    expect(html).not.toContain('href="/milestones"')
    expect(html).toContain('에픽·마일스톤')
    expect(html).toContain('>5</kbd>')
  })

  it('/messages(메시지)와 /commits(커밋 조회) 메뉴를 노출한다', () => {
    const html = renderSidebar()
    expect(html).toContain('href="/messages"')
    expect(html).toContain('메시지')
    expect(html).toContain('href="/commits"')
    expect(html).toContain('커밋 조회')
  })

  it('폐기된 주제 관리 메뉴를 노출하지 않는다', () => {
    const html = renderSidebar('DEMO')
    expect(html).not.toContain('주제 관리')

    const project: Project = {
      key: 'DEMO',
      name: '데모 프로젝트',
      status: 'active',
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
      created_by: 'owner',
      updated_by: 'owner',
    }
    const tree = ProjectMenuActions({
      current: project,
      onCreate: () => {},
      onEdit: () => {},
      onDelete: () => {},
    })
    const texts: string[] = []
    const collect = (node: unknown) => {
      if (typeof node === 'string') {
        texts.push(node)
        return
      }
      if (Array.isArray(node)) {
        for (const item of node) collect(item)
        return
      }
      if (isValidElement(node)) {
        const el = node as ReactElement<{ children?: unknown }>
        collect(el.props.children)
      }
    }
    collect(tree)
    const joined = texts.join(' ')
    expect(joined).toContain('새 프로젝트')
    expect(joined).toContain('설정')
    expect(joined).toContain('삭제')
    expect(joined).not.toContain('주제 관리')
  })
})
