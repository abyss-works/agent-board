import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it, vi } from 'vitest'
import { ApiClient, type MessageListParams } from '@/api/client'
import { messageQueryKey, messagesQueryKey } from '@/api/queries'
import type { Message, Page } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { MessageDetailPanel, MessageFilterBar, MessagesPage } from './messages-page'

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
  throw new Error('메시지 화면이 실제 HTTP 요청을 보냈습니다.')
})

function messageFixture(overrides: Partial<Message> = {}): Message {
  return {
    id: 10,
    project: 'APP',
    to: 'reviewer',
    to_session: null,
    to_role: null,
    issue: 'APP-12',
    reply_to: null,
    reply_count: 1,
    title: '배포 전 최종 확인 요청',
    state: 'active',
    age: '5m',
    created_at: '2026-12-07T08:00:00.000Z',
    created_by: 'worker-a',
    created_session: 'sess-main-1',
    created_host: 'dev-host',
    expires_at: '2026-12-14T08:00:00.000Z',
    deleted_at: null,
    deleted_by: null,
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
  project?: string | null
  actor?: string
  messages?: Message[]
  listParams?: MessageListParams
  detail?: Message
  initialEntry?: string
}

function renderMessages({
  project = 'APP',
  actor = 'owner',
  messages = [],
  listParams,
  detail,
  initialEntry = '/messages',
}: RenderOptions = {}): string {
  const client = new QueryClient()
  if (project !== null) {
    const params: MessageListParams = listParams ?? { limit: 200 }
    const page: Page<Message> = { items: messages, total: messages.length, limit: 200, offset: 0 }
    client.setQueryData(messagesQueryKey(project, params), page)
  }
  if (detail) {
    client.setQueryData(messageQueryKey(detail.id), detail)
  }

  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={{ ...defaultState, project, actor }}>
        <ApiContext.Provider value={api}>
          <MemoryRouter initialEntries={[initialEntry]}>
            <MessagesPage />
          </MemoryRouter>
        </ApiContext.Provider>
      </AppStateContext.Provider>
    </QueryClientProvider>,
  )
}

describe('메시지 공간 화면', () => {
  it('프로젝트가 선택되지 않으면 안내 문구를 표시한다', () => {
    const html = renderMessages({ project: null })
    expect(html).toContain('프로젝트를 선택한 뒤')
  })

  it('메시지 목록과 선택된 상세(본문·메타·만료 시각 KST·이슈 링크·읽음 목록·답글)를 렌더링한다', () => {
    const listItem = messageFixture({
      id: 10,
      to: 'reviewer',
      to_role: 'main',
      to_session: { actor: 'worker-b', session_id: 'sess-2' },
      issue: 'APP-12',
      reply_count: 1,
      title: '배포 전 최종 확인 요청',
      state: 'active',
      age: '5m',
    })
    const expiredItem = messageFixture({
      id: 11,
      to: null,
      issue: null,
      reply_count: 0,
      title: '만료된 공지',
      state: 'expired',
      age: '8d',
    })
    const detail = messageFixture({
      ...listItem,
      body: '확인 사항: **체크리스트** [링크](javascript:alert(1))',
      reads: [
        {
          message_id: 10,
          reader: 'owner',
          read_at: '2026-12-07T08:15:30.000Z',
          read_by: 'owner',
          read_session: 'web-session',
          read_host: 'web',
        },
      ],
      replies: [
        messageFixture({
          id: 12,
          reply_to: 10,
          reply_count: 0,
          title: '확인 완료',
          body: '이상 없습니다.',
          created_by: 'reviewer',
          created_session: 'sess-rev-1',
          age: '2m',
        }),
      ],
    })

    const html = renderMessages({
      messages: [listItem, expiredItem],
      detail,
      initialEntry: '/messages?id=10',
    })

    expect(html).toContain('배포 전 최종 확인 요청')
    expect(html).toContain('만료된 공지')
    expect(html).toContain('>활성</span>')
    expect(html).toContain('>만료</span>')
    expect(html).toContain('@reviewer')
    expect(html).toContain('역할:main')
    expect(html).toContain('worker-b/sess-2')
    expect(html).toContain('href="/issues/APP-12"')
    expect(html).toContain('sess-main-1')
    expect(html).toContain('dev-host')
    expect(html).toContain('5m')
    expect(html).toContain('답글 1')
    // 본문 마크다운 렌더링 및 위험한 javascript: URL 차단 확인
    expect(html).toContain('<strong>체크리스트</strong>')
    expect(html).not.toContain('javascript:alert')
    // 만료 시각 KST (2026-12-14T08:00:00Z -> 2026-12-14 17:00:00 KST)
    expect(html).toContain('2026-12-14 17:00:00')
    // 읽음 목록 및 답글
    expect(html).toContain('owner')
    expect(html).toContain('2026-12-07 17:15:30')
    expect(html).toContain('확인 완료')
    expect(html).toContain('이상 없습니다.')
    expect(html).toContain('확인 표시')
  })

  it('unread_by 토글 필터가 활성화되면 현재 actor를 unread_by로 전달한다', () => {
    const unreadMsg = messageFixture({ id: 21, title: '미확인 메시지' })
    const html = renderMessages({
      actor: 'alice',
      messages: [unreadMsg],
      listParams: { unread_by: 'alice', limit: 200 },
      initialEntry: '/messages?unread=true',
    })

    expect(html).toContain('미확인 메시지')
    expect(html).toContain('aria-pressed="true"')

    const onToggleUnread = vi.fn()
    const onToggleAll = vi.fn()
    const onToChange = vi.fn()
    const tree = MessageFilterBar({
      to: '',
      unreadOnly: false,
      includeAll: false,
      onToChange,
      onToggleUnread,
      onToggleAll,
    })

    const unreadBtn = findElements(tree, (el) => el.props['aria-label'] === '미확인만 보기')
    expect(unreadBtn).toHaveLength(1)
    ;(unreadBtn[0].props.onClick as () => void)()
    expect(onToggleUnread).toHaveBeenCalledTimes(1)

    const allBtn = findElements(tree, (el) => el.props['aria-label'] === '만료·삭제 포함')
    expect(allBtn).toHaveLength(1)
    ;(allBtn[0].props.onClick as () => void)()
    expect(onToggleAll).toHaveBeenCalledTimes(1)
  })

  it('MessageDetailPanel은 활성 메시지에서 확인 표시 클릭 시 ack 콜백을 호출하고 비활성 메시지에서는 버튼을 숨긴다', () => {
    const onAck = vi.fn()
    const onClose = vi.fn()
    const activeMsg = messageFixture({ id: 33, state: 'active', body: '내용', reads: [], replies: [] })

    const activeTree = MessageDetailPanel({
      message: activeMsg,
      isPending: false,
      error: null,
      ackPending: false,
      canAck: true,
      onAck,
      onClose,
    })

    const ackBtns = findElements(activeTree, (el) => el.props['aria-label'] === '메시지 확인 표시')
    expect(ackBtns).toHaveLength(1)
    ;(ackBtns[0].props.onClick as () => void)()
    expect(onAck).toHaveBeenCalledWith(33)

    const deletedMsg = messageFixture({
      id: 34,
      state: 'deleted',
      deleted_at: '2026-12-07T09:00:00.000Z',
      deleted_by: 'owner',
      reads: [],
      replies: [],
    })
    const deletedTree = MessageDetailPanel({
      message: deletedMsg,
      isPending: false,
      error: null,
      ackPending: false,
      canAck: true,
      onAck,
      onClose,
    })
    const deletedAckBtns = findElements(deletedTree, (el) => el.props['aria-label'] === '메시지 확인 표시')
    expect(deletedAckBtns).toHaveLength(0)
  })
})
