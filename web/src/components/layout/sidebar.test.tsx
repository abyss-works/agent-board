import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiClient, NetworkError } from '@/api/client'
import { QUERY_ROOT } from '@/api/queries'
import type { Actor, AuthSession, Page, Project } from '@/api/types'
import { connection } from '@/app/connection'
import { ApiContext, AppStateContext, type AppState, type AuthStatus } from '@/app/state'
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

interface RenderSidebarOptions {
  project?: string | null
  actor?: string
  authStatus?: AuthStatus
  authSession?: AuthSession | null
  actors?: Actor[]
}

function renderSidebar(projectOrOpts: string | null | RenderSidebarOptions = 'DEMO'): string {
  const opts: RenderSidebarOptions =
    typeof projectOrOpts === 'object' && projectOrOpts !== null ? projectOrOpts : { project: projectOrOpts }
  const project = opts.project === undefined ? 'DEMO' : opts.project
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
  const actorItems = opts.actors ?? []
  const actors: Page<Actor> = {
    items: actorItems,
    total: actorItems.length,
    limit: 200,
    offset: 0,
  }
  client.setQueryData([QUERY_ROOT, 'projects'], projects)
  client.setQueryData([QUERY_ROOT, 'actors'], actors)

  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider
        value={{
          ...defaultState,
          project,
          actor: opts.actor ?? defaultState.actor,
          authStatus: opts.authStatus,
          authSession: opts.authSession,
        }}
      >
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

  it('쿠키 세션 모드에서는 사용자 전환 드롭다운을 숨기고 본인 사용자와 패스키 등록 유도 링크를 표시한다', () => {
    const twoUsers: Actor[] = [
      { id: 'owner', kind: 'user', active: true },
      { id: 'alice', kind: 'user', active: true },
    ]
    const sessionWithoutPasskey: AuthSession = {
      authenticated: true,
      actor: 'owner',
      session_id: 1,
      expires_at: '2026-12-31T00:00:00Z',
      has_passkey: false,
      passkey_count: 0,
      local_mode: false,
      needs_setup: false,
      passkey_available: false,
    }

    const html = renderSidebar({
      authStatus: 'authenticated',
      authSession: sessionWithoutPasskey,
      actors: twoUsers,
    })

    expect(html).not.toContain('title="행위자 바꾸기"')
    expect(html).toContain('사용자 ')
    expect(html).toContain('owner')
    expect(html).toContain('패스키 등록하기')
    expect(html).toContain('href="/actors"')
    expect(html).toContain('로그아웃')
    expect(html).not.toContain('로컬 자동 접속')

    const htmlWithPasskey = renderSidebar({
      authStatus: 'authenticated',
      authSession: { ...sessionWithoutPasskey, has_passkey: true, passkey_count: 1, passkey_available: true },
      actors: twoUsers,
    })
    expect(htmlWithPasskey).not.toContain('패스키 등록하기')
    expect(htmlWithPasskey).toContain('로그아웃')
  })

  it('authStatus가 없는 기존 모드에서는 사용자 행위자가 둘 이상일 때 전환 드롭다운을 유지한다', () => {
    const html = renderSidebar({
      actors: [
        { id: 'owner', kind: 'user', active: true },
        { id: 'alice', kind: 'user', active: true },
      ],
    })

    expect(html).toContain('title="행위자 바꾸기"')
    expect(html).toContain('행위자 ')
    expect(html).toContain('로그아웃')
    expect(html).not.toContain('패스키 등록하기')
  })

  it('local_mode 세션에서는 로그아웃 버튼을 숨기고 로컬 자동 접속 표시를 보여 주며 패스키 등록 유도를 숨긴다', () => {
    const html = renderSidebar({
      authStatus: 'authenticated',
      authSession: {
        authenticated: true,
        actor: 'owner',
        session_id: 2,
        expires_at: '2026-12-31T00:00:00Z',
        has_passkey: false,
        passkey_count: 0,
        local_mode: true,
        needs_setup: false,
        passkey_available: false,
      },
      actors: [
        { id: 'owner', kind: 'user', active: true },
        { id: 'alice', kind: 'user', active: true },
      ],
    })

    expect(html).not.toContain('title="행위자 바꾸기"')
    expect(html).not.toContain('로그아웃')
    expect(html).toContain('로컬 자동 접속')
    expect(html).not.toContain('패스키 등록하기')
  })

  it('auth_mode가 none이면 local_mode가 false여도 패스키 등록 유도와 로그아웃 버튼을 숨긴다', () => {
    const noAuthHtml = renderSidebar({
      authStatus: 'authenticated',
      authSession: {
        authenticated: true,
        actor: 'owner',
        session_id: null,
        expires_at: null,
        has_passkey: false,
        passkey_count: 0,
        local_mode: false,
        auth_mode: 'none',
        needs_setup: false,
        passkey_available: false,
      },
    })

    expect(noAuthHtml).not.toContain('패스키 등록하기')
    expect(noAuthHtml).not.toContain('로그아웃')
    expect(noAuthHtml).not.toContain('로컬 자동 접속')

    const requiredHtml = renderSidebar({
      authStatus: 'authenticated',
      authSession: {
        authenticated: true,
        actor: 'owner',
        session_id: 3,
        expires_at: '2026-12-31T00:00:00Z',
        has_passkey: false,
        passkey_count: 0,
        local_mode: false,
        auth_mode: 'required',
        needs_setup: false,
        passkey_available: false,
      },
    })

    expect(requiredHtml).toContain('패스키 등록하기')
    expect(requiredHtml).toContain('로그아웃')
  })
})
