import { isValidElement, type ChangeEvent, type FormEvent, type ReactElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '@/api/client'
import type { AuthSession, PasskeyBeginLoginResponse, PasskeyLoginCredentialPayload } from '@/api/types'
import { AppStateContext, BASE_URL, CLIENT_HOST, type AppState } from '@/app/state'

interface HookHarness {
  states: unknown[]
  cursor: number
  contexts: Map<unknown, unknown>
}

let activeHarness: HookHarness | null = null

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

const mockBeginPasskeyLogin = vi.fn()
const mockFinishPasskeyLogin = vi.fn()
const mockConsumeAuthLink = vi.fn()

vi.mock('@/api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/client')>()
  return {
    ...actual,
    beginPasskeyLogin: (...args: unknown[]) => mockBeginPasskeyLogin(...args),
    finishPasskeyLogin: (...args: unknown[]) => mockFinishPasskeyLogin(...args),
    consumeAuthLink: (...args: unknown[]) => mockConsumeAuthLink(...args),
  }
})

const mockIsPasskeySupported = vi.fn<() => boolean>()
const mockGetPasskeyAssertion = vi.fn()

vi.mock('@/lib/webauthn', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/webauthn')>()
  return {
    ...actual,
    isPasskeySupported: () => mockIsPasskeySupported(),
    getPasskeyAssertion: (...args: unknown[]) => mockGetPasskeyAssertion(...args),
  }
})

type HealthState =
  | { isPending: true; isError: false; data: undefined }
  | { isPending: false; isError: true; data: undefined }
  | { isPending: false; isError: false; data: { status: string; version: string; api_version: number } }

let healthState: HealthState = {
  isPending: false,
  isError: false,
  data: { status: 'ok', version: 'vgit-deadbeef', api_version: 1 },
}

vi.mock('@/api/queries', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/queries')>()
  return {
    ...actual,
    useHealth: () => healthState,
  }
})

import { LoginPage } from './login-page'

function sessionFixture(overrides: Partial<AuthSession> = {}): AuthSession {
  return {
    authenticated: false,
    actor: null,
    session_id: null,
    expires_at: null,
    has_passkey: true,
    passkey_count: 1,
    local_mode: false,
    needs_setup: false,
    passkey_available: true,
    ...overrides,
  }
}

function appStateFixture(overrides: Partial<AppState> = {}): AppState {
  return {
    token: null,
    actor: null,
    project: null,
    sessionId: 'web-session',
    authNotice: null,
    authStatus: 'unauthenticated',
    authSession: sessionFixture(),
    login: vi.fn(),
    logout: vi.fn(),
    selectActor: vi.fn(),
    selectProject: vi.fn(),
    applyAuthSession: vi.fn(),
    refreshAuthSession: vi.fn(),
    ...overrides,
  }
}

function renderHtml(state: AppState): string {
  return renderToStaticMarkup(
    <AppStateContext.Provider value={state}>
      <LoginPage />
    </AppStateContext.Provider>,
  )
}

function mountLoginPage(state: AppState) {
  const harness: HookHarness = {
    states: [],
    cursor: 0,
    contexts: new Map([[AppStateContext, state]]),
  }
  const render = (): ReactElement => {
    harness.cursor = 0
    activeHarness = harness
    try {
      return LoginPage()
    } finally {
      activeHarness = null
    }
  }
  return { render }
}

function textContent(node: unknown): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textContent).join('')
  if (isValidElement(node)) {
    const el = node as ReactElement<{ children?: unknown }>
    return textContent(el.props.children)
  }
  return ''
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

beforeEach(() => {
  vi.stubGlobal('window', { location: { host: 'board.example.com' } })
  healthState = {
    isPending: false,
    isError: false,
    data: { status: 'ok', version: 'vgit-deadbeef', api_version: 1 },
  }
  mockIsPasskeySupported.mockReturnValue(true)
  mockBeginPasskeyLogin.mockReset()
  mockFinishPasskeyLogin.mockReset()
  mockConsumeAuthLink.mockReset()
  mockGetPasskeyAssertion.mockReset()
})

afterEach(() => {
  activeHarness = null
  vi.unstubAllGlobals()
})

describe('LoginPage', () => {
  it('일반 모드에서 패스키로 로그인 주 버튼을 표시하고 내부 구현 용어를 단 하나도 노출하지 않는다', () => {
    const html = renderHtml(appStateFixture())

    expect(html).toContain('agent-board')
    expect(html).toContain('워크스페이스에 로그인합니다')
    expect(html).toContain('서버 연결됨')
    expect(html).toContain('board.example.com')
    expect(html).toContain('패스키로 로그인')
    expect(html).toContain('1회용 초대·로그인 링크로 들어가기')

    for (const forbidden of ['AGB_TOKEN', '공용 토큰', 'localStorage', 'Authorization', 'Bearer', 'vgit-', 'API v1']) {
      expect(html).not.toContain(forbidden)
    }
  })

  it('패스키로 로그인 클릭 시 beginPasskeyLogin -> getPasskeyAssertion -> finishPasskeyLogin -> applyAuthSession 순서로 완료한다', async () => {
    const applyAuthSession = vi.fn()
    const beginResponse: PasskeyBeginLoginResponse = {
      challenge_id: 'challenge-1',
      publicKey: {
        challenge: 'Y2hhbGxlbmdl',
        rpId: 'board.example.com',
        userVerification: 'preferred',
      },
    }
    const assertion: PasskeyLoginCredentialPayload = {
      id: 'cred-1',
      rawId: 'Y3JlZC0x',
      type: 'public-key',
      response: {
        clientDataJSON: 'Y2xpZW50',
        authenticatorData: 'YXV0aA',
        signature: 'c2ln',
      },
    }
    const authenticatedSession = sessionFixture({
      authenticated: true,
      actor: 'owner',
      session_id: 7,
      expires_at: '2026-12-14T00:00:00Z',
    })

    const callOrder: string[] = []
    mockBeginPasskeyLogin.mockImplementation(async () => {
      callOrder.push('begin')
      return beginResponse
    })
    mockGetPasskeyAssertion.mockImplementation(async () => {
      callOrder.push('assert')
      return assertion
    })
    mockFinishPasskeyLogin.mockImplementation(async () => {
      callOrder.push('finish')
      return authenticatedSession
    })
    applyAuthSession.mockImplementation(() => {
      callOrder.push('apply')
    })

    const { render } = mountLoginPage(appStateFixture({ applyAuthSession }))
    const tree = render()
    const passkeyButtons = findElements(
      tree,
      (el) => typeof el.props.onClick === 'function' && textContent(el).includes('패스키로 로그인'),
    )
    expect(passkeyButtons).toHaveLength(1)

    ;(passkeyButtons[0].props.onClick as () => void)()

    await vi.waitFor(() => {
      expect(callOrder).toEqual(['begin', 'assert', 'finish', 'apply'])
    })
    expect(mockBeginPasskeyLogin).toHaveBeenCalledWith(BASE_URL, CLIENT_HOST)
    expect(mockGetPasskeyAssertion).toHaveBeenCalledWith(beginResponse.publicKey)
    expect(mockFinishPasskeyLogin).toHaveBeenCalledWith(BASE_URL, CLIENT_HOST, {
      challenge_id: 'challenge-1',
      credential: assertion,
    })
    expect(applyAuthSession).toHaveBeenCalledWith(authenticatedSession)
  })

  it('패스키 인증 오류가 발생하면 한국어 안내 문구를 표시하고 세션을 적용하지 않는다', async () => {
    const applyAuthSession = vi.fn()
    mockBeginPasskeyLogin.mockResolvedValue({
      challenge_id: 'challenge-err',
      publicKey: { challenge: 'Y2hhbGxlbmdl' },
    })
    mockGetPasskeyAssertion.mockRejectedValue(new DOMException('cancelled', 'NotAllowedError'))

    const { render } = mountLoginPage(appStateFixture({ applyAuthSession }))
    const tree = render()
    const passkeyBtn = findElements(
      tree,
      (el) => typeof el.props.onClick === 'function' && textContent(el).includes('패스키로 로그인'),
    )[0]

    ;(passkeyBtn.props.onClick as () => void)()

    await vi.waitFor(() => {
      const afterTree = render()
      const alerts = findElements(afterTree, (el) => el.props.role === 'alert')
      expect(alerts).toHaveLength(1)
      expect(textContent(alerts[0])).toContain('패스키 인증이 취소되었거나 등록된 패스키가 없습니다.')
    })
    expect(applyAuthSession).not.toHaveBeenCalled()
  })

  it('접이식 1회용 초대·로그인 링크 영역을 열어 전체 URL을 제출하면 코드를 추출해 consumeAuthLink와 applyAuthSession을 호출한다', async () => {
    const applyAuthSession = vi.fn()
    const authenticatedSession = sessionFixture({
      authenticated: true,
      actor: 'alice',
      session_id: 11,
    })
    mockConsumeAuthLink.mockResolvedValue(authenticatedSession)

    const { render } = mountLoginPage(appStateFixture({ applyAuthSession }))
    const initialTree = render()

    // 기본 닫힘 상태에서는 링크 입력창이 보이지 않는다.
    expect(
      findElements(initialTree, (el) => el.props.placeholder === '초대 링크 또는 1회용 코드를 붙여 넣으세요'),
    ).toHaveLength(0)

    const toggleButtons = findElements(
      initialTree,
      (el) => typeof el.props.onClick === 'function' && textContent(el).includes('1회용 초대·로그인 링크로 들어가기'),
    )
    expect(toggleButtons).toHaveLength(1)
    ;(toggleButtons[0].props.onClick as () => void)()

    const openedTree = render()
    const inputs = findElements(
      openedTree,
      (el) => el.props.placeholder === '초대 링크 또는 1회용 코드를 붙여 넣으세요',
    )
    expect(inputs).toHaveLength(1)
    expect(textContent(openedTree)).toContain(
      '관리자가 발급한 1회용 링크를 열거나 터미널에서 agb web으로 바로 접속할 수 있습니다.',
    )
    expect(textContent(openedTree)).toContain('링크로 로그인')

    ;(inputs[0].props.onChange as (e: ChangeEvent<HTMLInputElement>) => void)({
      target: { value: 'https://board.example.com/?login=agbl_test123' },
    } as ChangeEvent<HTMLInputElement>)

    const filledTree = render()
    const forms = findElements(filledTree, (el) => el.type === 'form')
    expect(forms).toHaveLength(1)
    const preventDefault = vi.fn()
    ;(forms[0].props.onSubmit as (e: FormEvent) => void)({
      preventDefault,
    } as unknown as FormEvent)

    await vi.waitFor(() => {
      expect(applyAuthSession).toHaveBeenCalledWith(authenticatedSession)
    })
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(mockConsumeAuthLink).toHaveBeenCalledWith(BASE_URL, CLIENT_HOST, 'agbl_test123')
  })

  it('공백만 입력된 1회용 링크 폼 제출 시 consumeAuthLink를 호출하지 않는다', async () => {
    const { render } = mountLoginPage(appStateFixture())
    const toggleBtn = findElements(
      render(),
      (el) => typeof el.props.onClick === 'function' && textContent(el).includes('1회용 초대·로그인 링크로 들어가기'),
    )[0]
    ;(toggleBtn.props.onClick as () => void)()

    const input = findElements(
      render(),
      (el) => el.props.placeholder === '초대 링크 또는 1회용 코드를 붙여 넣으세요',
    )[0]
    ;(input.props.onChange as (e: ChangeEvent<HTMLInputElement>) => void)({
      target: { value: '   ' },
    } as ChangeEvent<HTMLInputElement>)

    const form = findElements(render(), (el) => el.type === 'form')[0]
    const preventDefault = vi.fn()
    ;(form.props.onSubmit as (e: FormEvent) => void)({
      preventDefault,
    } as unknown as FormEvent)

    await Promise.resolve()
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(mockConsumeAuthLink).not.toHaveBeenCalled()
  })

  it('needs_setup이 true이면 첫 사용자 시작하기 카드와 개통 코드 입력창을 기본 노출하고 제출이 동작한다', async () => {
    const applyAuthSession = vi.fn()
    const setupSession = sessionFixture({
      authenticated: true,
      actor: 'owner',
      session_id: 1,
      needs_setup: false,
      has_passkey: false,
      passkey_count: 0,
    })
    mockConsumeAuthLink.mockResolvedValue(setupSession)

    const state = appStateFixture({
      authSession: sessionFixture({ needs_setup: true, has_passkey: false, passkey_count: 0 }),
      applyAuthSession,
    })

    const html = renderHtml(state)
    expect(html).toContain('첫 사용자 개통을 진행합니다')
    expect(html).toContain('첫 사용자 시작하기')
    expect(html).toContain(
      '서버 시작 안내에 출력된 1회용 개통 링크를 열거나 개통 코드를 입력하면 바로 로그인하고 패스키를 등록할 수 있습니다.',
    )
    expect(html).toContain('시작하기')
    expect(html).not.toContain('패스키로 로그인')

    const { render } = mountLoginPage(state)
    const tree = render()
    const inputs = findElements(tree, (el) => typeof el.props.onChange === 'function' && el.props.id === 'auth-link')
    expect(inputs).toHaveLength(1)

    ;(inputs[0].props.onChange as (e: ChangeEvent<HTMLInputElement>) => void)({
      target: { value: 'https://board.example.com/?login=agbl_setup42' },
    } as ChangeEvent<HTMLInputElement>)

    const filledTree = render()
    const forms = findElements(filledTree, (el) => el.type === 'form')
    expect(forms).toHaveLength(1)
    const preventDefault = vi.fn()
    ;(forms[0].props.onSubmit as (e: FormEvent) => void)({
      preventDefault,
    } as unknown as FormEvent)

    await vi.waitFor(() => {
      expect(applyAuthSession).toHaveBeenCalledWith(setupSession)
    })
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(mockConsumeAuthLink).toHaveBeenCalledWith(BASE_URL, CLIENT_HOST, 'agbl_setup42')
  })

  it('패스키 미지원 브라우저에서는 안내 문구와 함께 1회용 링크 입력창을 기본으로 열어 둔다', () => {
    mockIsPasskeySupported.mockReturnValue(false)
    const html = renderHtml(appStateFixture())

    expect(html).toContain(
      '이 브라우저 환경에서는 패스키를 사용할 수 없습니다. 아래 1회용 로그인 링크를 사용해 주세요.',
    )
    expect(html).toContain('초대 링크 또는 1회용 코드를 붙여 넣으세요')
    expect(html).toContain('링크로 로그인')
  })

  it('패스키 로그인에서 422 ApiError가 반환되면 세부 안내 문구(details[0].message)를 우선 표시한다', async () => {
    const applyAuthSession = vi.fn()
    mockBeginPasskeyLogin.mockRejectedValue(
      new ApiError(422, 'validation_failed', '요청 값이 규칙에 맞지 않습니다.', [
        {
          field: 'host',
          reason: 'passkey_requires_domain_or_localhost',
          message: '패스키는 도메인 또는 localhost 주소에서만 사용할 수 있습니다.',
        },
      ]),
    )

    const { render } = mountLoginPage(appStateFixture({ applyAuthSession }))
    const tree = render()
    const passkeyBtn = findElements(
      tree,
      (el) => typeof el.props.onClick === 'function' && textContent(el).includes('패스키로 로그인'),
    )[0]

    ;(passkeyBtn.props.onClick as () => void)()

    await vi.waitFor(() => {
      const afterTree = render()
      const alerts = findElements(afterTree, (el) => el.props.role === 'alert')
      expect(alerts).toHaveLength(1)
      expect(textContent(alerts[0])).toContain('패스키는 도메인 또는 localhost 주소에서만 사용할 수 있습니다.')
    })
    expect(applyAuthSession).not.toHaveBeenCalled()
  })

  it('서버 연결 상태와 authNotice를 적절히 표시한다', () => {
    healthState = { isPending: true, isError: false, data: undefined }
    expect(renderHtml(appStateFixture())).toContain('서버 상태 확인 중')

    healthState = { isPending: false, isError: true, data: undefined }
    const errorHtml = renderHtml(appStateFixture({ authNotice: '세션이 만료되었습니다. 다시 로그인해 주세요.' }))
    expect(errorHtml).toContain('서버에 연결할 수 없습니다. 꺼져 있거나 주소가 다릅니다.')
    expect(errorHtml).toContain('세션이 만료되었습니다. 다시 로그인해 주세요.')
  })
})
