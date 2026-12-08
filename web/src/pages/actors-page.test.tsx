import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { isValidElement, type FormEvent, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiClient, ApiError } from '@/api/client'
import { PASSKEYS_QUERY_KEY, actorsQueryKey } from '@/api/queries'
import { actorFixture } from '@/api/test-fixtures'
import type { Actor, AuthLinkCreated, PasskeySummary } from '@/api/types'
import { ApiContext, AppStateContext, type AppState } from '@/app/state'
import { formatKst } from '@/lib/time'
import { ActorErrorAlert, ActorTable, ActorsPage, IssuedAuthLinkBanner, PasskeySection } from './actors-page'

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

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: status === 204 ? undefined : { 'content-type': 'application/json; charset=utf-8' },
  })
}

function passkeyFixture(partial: Partial<PasskeySummary> = {}): PasskeySummary {
  return {
    id: 1,
    actor: 'alice',
    credential_id: 'cred-1',
    name: '작업 PC',
    transports: ['internal'],
    created_at: '2026-12-05T01:00:00.000Z',
    last_used_at: '2026-12-06T02:30:00.000Z',
    ...partial,
  }
}

function createMockAuthFetch() {
  const calls: Array<{ method: string; url: string; body: unknown }> = []
  const fetchFn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    const method = (init?.method ?? 'GET').toUpperCase()
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ method, url, body })

    if (method === 'GET' && url === '/v1/auth/passkeys') {
      return jsonResponse({ items: [passkeyFixture()] })
    }
    if (method === 'POST' && url === '/v1/auth/passkey/register/begin') {
      return jsonResponse({
        challenge_id: 'chg-reg-1',
        publicKey: {
          challenge: 'YWJjZA',
          rp: { id: 'localhost', name: 'agent-board' },
          user: { id: 'dXNlci0x', name: 'alice', displayName: 'alice' },
          pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
        },
      })
    }
    if (method === 'POST' && url === '/v1/auth/passkey/register/finish') {
      return jsonResponse(
        passkeyFixture({
          id: 9,
          name: typeof (body as { name?: unknown })?.name === 'string' ? (body as { name: string }).name : '',
        }),
        201,
      )
    }
    if (method === 'DELETE' && /^\/v1\/auth\/passkeys\/\d+$/.test(url)) {
      return jsonResponse(null, 204)
    }
    if (method === 'POST' && url === '/v1/auth/links') {
      const targetActor = (body as { actor?: string })?.actor ?? 'alice'
      const created: AuthLinkCreated = {
        id: 42,
        actor: targetActor,
        kind: 'invite',
        code: 'one-time-code',
        path: '/?login=one-time-code',
        expires_at: '2026-12-08T12:00:00.000Z',
        created_by: 'alice',
      }
      return jsonResponse(created, 201)
    }
    throw new Error(`예상하지 못한 요청: ${method} ${url}`)
  })
  return { fetchFn, calls }
}

const api = new ApiClient({ baseUrl: '', token: 'token', actor: 'alice', sessionId: 'web-session', clientHost: 'web' }, () => {
  throw new Error('행위자 관리 화면이 실제 HTTP 요청을 보냈습니다.')
})

afterEach(() => {
  vi.unstubAllGlobals()
})

function renderActors({
  items,
  passkeys = [],
  includeInactive = false,
  initialEntry = '/actors',
  stateOverrides,
}: {
  items: Actor[]
  passkeys?: PasskeySummary[]
  includeInactive?: boolean
  initialEntry?: string
  stateOverrides?: Partial<AppState>
}): string {
  const client = new QueryClient()
  client.setQueryData(actorsQueryKey(includeInactive), { items })
  client.setQueryData(PASSKEYS_QUERY_KEY, { items: passkeys })
  return renderToStaticMarkup(
    <QueryClientProvider client={client}>
      <AppStateContext.Provider value={{ ...defaultState, ...stateOverrides }}>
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

  it('내 패스키 목록(이름·미지정 폴백·등록 시각·최근 사용·폐기 버튼)과 빈 상태·미지원 안내를 표시한다', () => {
    const p1 = passkeyFixture({ id: 1, name: '작업 PC', created_at: '2026-12-05T01:00:00.000Z', last_used_at: '2026-12-06T02:30:00.000Z' })
    const p2 = passkeyFixture({ id: 7, name: '', created_at: '2026-12-05T03:00:00.000Z', last_used_at: null })

    const html = renderActors({
      items: [actorFixture({ id: 'alice', kind: 'user', active: true })],
      passkeys: [p1, p2],
    })

    expect(html).toContain('aria-label="내 패스키 관리"')
    expect(html).toContain('기기 이름 (선택, 예: 작업 PC)')
    expect(html).toContain('이 기기에 패스키 등록')
    expect(html).toContain('이 브라우저 환경에서는 패스키 등록을 지원하지 않습니다. HTTPS 또는 localhost에서 시도해 주세요.')
    expect(html).toContain('작업 PC')
    expect(html).toContain('패스키 #7')
    expect(html).toContain(formatKst(p1.created_at))
    expect(html).toContain(formatKst(p1.last_used_at!))
    expect(html).toContain('aria-label="작업 PC 패스키 폐기"')
    expect(html).toContain('aria-label="패스키 #7 패스키 폐기"')

    const emptyHtml = renderActors({
      items: [actorFixture({ id: 'alice', kind: 'user', active: true })],
      passkeys: [],
    })
    expect(emptyHtml).toContain('등록된 패스키가 없습니다. 패스키를 등록하면 다음부터 버튼 한 번으로 로그인할 수 있습니다.')
  })

  it('패스키 등록 흐름(begin -> WebAuthn 생성 -> finish -> 후속 갱신)과 목록·폐기 API 호출을 수행한다', async () => {
    const { fetchFn, calls } = createMockAuthFetch()
    const mockApi = new ApiClient(
      { baseUrl: '', token: 'token', actor: 'alice', sessionId: 'web-session', clientHost: 'web' },
      fetchFn,
    )

    const listed = await mockApi.listPasskeys()
    expect(listed.items).toHaveLength(1)
    expect(calls[0]).toEqual({ method: 'GET', url: '/v1/auth/passkeys', body: undefined })

    const createCredential = vi.fn().mockResolvedValue({
      id: 'cred-new',
      rawId: 'cred-new',
      type: 'public-key',
      transports: ['internal'],
      response: { clientDataJSON: 'Y2xpZW50', attestationObject: 'YXR0ZXN0' },
    })
    const onRegisterStart = vi.fn()
    const onRegistered = vi.fn().mockResolvedValue(undefined)
    const onRegisterError = vi.fn()
    const onRegisterFinally = vi.fn()
    const onDelete = vi.fn()

    const tree = PasskeySection({
      items: listed.items,
      isPending: false,
      isError: false,
      error: null,
      supported: true,
      name: '  작업 PC  ',
      registering: false,
      deletingId: null,
      actionError: null,
      api: mockApi,
      createCredential,
      onNameChange: vi.fn(),
      onRegisterStart,
      onRegistered,
      onRegisterError,
      onRegisterFinally,
      onDelete,
      onRetry: vi.fn(),
    })

    const forms = findElements(tree, (el) => el.type === 'form')
    expect(forms).toHaveLength(1)
    const preventDefault = vi.fn()
    await (forms[0].props.onSubmit as (e: FormEvent) => Promise<void>)({ preventDefault } as unknown as FormEvent)

    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(onRegisterStart).toHaveBeenCalledTimes(1)
    expect(calls[1]).toEqual({
      method: 'POST',
      url: '/v1/auth/passkey/register/begin',
      body: { name: '작업 PC' },
    })
    expect(createCredential).toHaveBeenCalledWith(
      expect.objectContaining({
        challenge: 'YWJjZA',
        rp: { id: 'localhost', name: 'agent-board' },
      }),
    )
    expect(calls[2]).toEqual({
      method: 'POST',
      url: '/v1/auth/passkey/register/finish',
      body: {
        challenge_id: 'chg-reg-1',
        name: '작업 PC',
        credential: {
          id: 'cred-new',
          rawId: 'cred-new',
          type: 'public-key',
          transports: ['internal'],
          response: { clientDataJSON: 'Y2xpZW50', attestationObject: 'YXR0ZXN0' },
        },
      },
    })
    expect(onRegistered).toHaveBeenCalledTimes(1)
    expect(onRegisterError).not.toHaveBeenCalled()
    expect(onRegisterFinally).toHaveBeenCalledTimes(1)

    const deleteBtns = findElements(tree, (el) => el.props['aria-label'] === '작업 PC 패스키 폐기')
    expect(deleteBtns).toHaveLength(1)
    ;(deleteBtns[0].props.onClick as () => void)()
    expect(onDelete).toHaveBeenCalledWith(listed.items[0])

    await mockApi.deletePasskey(listed.items[0].id)
    expect(calls[3]).toEqual({ method: 'DELETE', url: '/v1/auth/passkeys/1', body: undefined })

    // 이름이 비어 있거나 공백만 있으면 name 없이 등록 요청하고, WebAuthn 실패 시 오류 콜백과 종료 콜백을 호출한다.
    const emptyNameStart = vi.fn()
    const emptyNameDone = vi.fn()
    const emptyNameErr = vi.fn()
    const emptyNameFinally = vi.fn()
    const failingCreate = vi.fn().mockRejectedValue(new DOMException('cancelled', 'NotAllowedError'))
    const failTree = PasskeySection({
      items: [],
      isPending: false,
      isError: false,
      error: null,
      supported: true,
      name: '   ',
      registering: false,
      deletingId: null,
      actionError: null,
      api: mockApi,
      createCredential: failingCreate,
      onNameChange: vi.fn(),
      onRegisterStart: emptyNameStart,
      onRegistered: emptyNameDone,
      onRegisterError: emptyNameErr,
      onRegisterFinally: emptyNameFinally,
      onDelete: vi.fn(),
      onRetry: vi.fn(),
    })
    const failForm = findElements(failTree, (el) => el.type === 'form')[0]
    await (failForm.props.onSubmit as (e: FormEvent) => Promise<void>)({ preventDefault: vi.fn() } as unknown as FormEvent)
    expect(calls[4]).toEqual({ method: 'POST', url: '/v1/auth/passkey/register/begin', body: {} })
    expect(emptyNameDone).not.toHaveBeenCalled()
    expect(emptyNameErr).toHaveBeenCalledTimes(1)
    expect(emptyNameFinally).toHaveBeenCalledTimes(1)
  })

  it('활성 user 행위자(system 제외)에만 초대·로그인 링크 버튼을 표시하고 발급 요청과 URL 배너를 동작시킨다', async () => {
    const { fetchFn, calls } = createMockAuthFetch()
    const mockApi = new ApiClient(
      { baseUrl: '', token: 'token', actor: 'alice', sessionId: 'web-session', clientHost: 'web' },
      fetchFn,
    )
    const onIssueAuthLink = vi.fn()
    const items: Actor[] = [
      actorFixture({ id: 'system', kind: 'agent', active: true }),
      actorFixture({ id: 'alice', kind: 'user', active: true }),
      actorFixture({ id: 'bob', kind: 'user', active: true }),
      actorFixture({ id: 'charlie', kind: 'user', active: false }),
      actorFixture({ id: 'claude', kind: 'agent', active: true }),
      actorFixture({ id: 'codex', kind: 'agent', active: false }),
    ]

    const tree = ActorTable({
      items,
      currentActor: 'alice',
      pendingActorId: null,
      pendingLinkActorId: null,
      onToggle: vi.fn(),
      onIssueAuthLink,
    })

    const aliceLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'alice 초대·로그인 링크 발급')
    const bobLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'bob 초대·로그인 링크 발급')
    const systemLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'system 초대·로그인 링크 발급')
    const charlieLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'charlie 초대·로그인 링크 발급')
    const claudeLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'claude 초대·로그인 링크 발급')
    const codexLinkBtn = findElements(tree, (el) => el.props['aria-label'] === 'codex 초대·로그인 링크 발급')

    expect(aliceLinkBtn).toHaveLength(1)
    expect(bobLinkBtn).toHaveLength(1)
    expect(systemLinkBtn).toHaveLength(0)
    expect(charlieLinkBtn).toHaveLength(0)
    expect(claudeLinkBtn).toHaveLength(0)
    expect(codexLinkBtn).toHaveLength(0)
    ;(bobLinkBtn[0].props.onClick as () => void)()
    expect(onIssueAuthLink).toHaveBeenCalledWith(items[2])

    const created = await mockApi.createAuthLink({ actor: 'bob' })
    expect(calls[0]).toEqual({ method: 'POST', url: '/v1/auth/links', body: { actor: 'bob' } })

    const fullUrl = `https://board.example.com${created.path}`
    const onCopy = vi.fn()
    const onClose = vi.fn()
    const bannerHtml = renderToStaticMarkup(
      <IssuedAuthLinkBanner link={created} url={fullUrl} onCopy={onCopy} onClose={onClose} />,
    )
    expect(bannerHtml).toContain('role="region"')
    expect(bannerHtml).toContain('aria-label="발급된 1회용 로그인 링크"')
    expect(bannerHtml).toContain('bob')
    expect(bannerHtml).toContain(formatKst(created.expires_at))
    expect(bannerHtml).toContain('1회용')
    expect(bannerHtml).toContain(fullUrl)
    expect(bannerHtml).toContain('복사')
    expect(bannerHtml).toContain('닫기')

    const bannerTree = IssuedAuthLinkBanner({ link: created, url: fullUrl, onCopy, onClose })
    const copyBtns = findElements(bannerTree, (el) => el.props['aria-label'] === '로그인 링크 복사')
    const closeBtns = findElements(bannerTree, (el) => el.props['aria-label'] === '발급된 링크 배너 닫기')
    expect(copyBtns).toHaveLength(1)
    expect(closeBtns).toHaveLength(1)
    ;(copyBtns[0].props.onClick as () => void)()
    ;(closeBtns[0].props.onClick as () => void)()
    expect(onCopy).toHaveBeenCalledWith(fullUrl)
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('auth_mode가 none이거나 local_mode이면 패스키 미등록 경고 배지를 숨기고 required 모드에서만 표시한다', () => {
    const baseSession = {
      authenticated: true,
      actor: 'alice',
      session_id: 1,
      expires_at: '2026-12-31T00:00:00Z',
      has_passkey: false,
      passkey_count: 0,
      local_mode: false,
      needs_setup: false,
      passkey_available: false,
    }
    const actors = [actorFixture({ id: 'alice', kind: 'user', active: true })]

    const requiredHtml = renderActors({
      items: actors,
      passkeys: [],
      stateOverrides: {
        authSession: { ...baseSession, auth_mode: 'required' },
      },
    })
    expect(requiredHtml).toContain('>미등록</span>')

    const noAuthHtml = renderActors({
      items: actors,
      passkeys: [],
      stateOverrides: {
        authSession: { ...baseSession, auth_mode: 'none', session_id: null, expires_at: null },
      },
    })
    expect(noAuthHtml).not.toContain('>미등록</span>')

    const localHtml = renderActors({
      items: actors,
      passkeys: [],
      stateOverrides: {
        authSession: { ...baseSession, local_mode: true },
      },
    })
    expect(localHtml).not.toContain('>미등록</span>')
  })
})
