import { userActorIds } from '@/lib/actors'
import type {
  Actor,
  ActorCreate,
  ActorPatch,
  Agenda,
  AuthLinkCreated,
  AuthSession,
  CommitLookupResponse,
  EpicWorkSpan,
  ErrorDetail,
  EventListResponse,
  Issue,
  Message,
  MessageRead,
  Page,
  PasskeyBeginLoginResponse,
  PasskeyBeginRegisterResponse,
  PasskeyLoginCredentialPayload,
  PasskeyRegisterCredentialPayload,
  PasskeySummary,
  RecordSummary,
  Session,
  VerificationState,
  WorkSpan,
} from './types'

export interface ClientConfig {
  /** 인스턴스 기준 경로. 개발은 '/api/local' 같은 프록시 접두어, 운영은 '' (같은 출처). */
  baseUrl: string
  /** 쿠키 세션 모드에서는 생략하거나 null로 둔다. 값이 있을 때만 Authorization 헤더를 보낸다. */
  token?: string | null
  /** 없으면 X-Actor를 보내지 않는다. 사용자 행위자를 알기 전 목록을 받을 때만 비운다. */
  actor?: string
  sessionId: string
  clientHost: string
}

export type QueryValue = string | number | boolean | null | undefined | readonly string[]
export type QueryParams = Record<string, QueryValue>

/** 서버가 돌려준 오류 응답 `{error:{code,message,details}}`. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly details: ErrorDetail[]

  constructor(status: number, code: string, message: string, details: ErrorDetail[] = []) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
  }

  /** 특정 필드의 첫 번째 세부 메시지. 없으면 null. */
  detailFor(field: string): string | null {
    const d = this.details.find((x) => x.field === field)
    return d?.message ?? d?.reason ?? null
  }
}

/** fetch 자체가 실패한 경우(브라우저가 개발 서버·호스트에 닿지 못함). */
export class NetworkError extends Error {
  constructor(cause?: unknown) {
    super('네트워크 오류로 요청을 보내지 못했습니다.', { cause })
    this.name = 'NetworkError'
  }
}

/** 게이트웨이가 502/503/504를 돌려주거나 응답이 JSON이 아닐 때. 서버가 꺼져 있다고 본다. */
export class ServerUnavailableError extends Error {
  readonly status: number

  constructor(status: number) {
    super('서버가 꺼져 있거나 응답하지 않습니다.')
    this.name = 'ServerUnavailableError'
    this.status = status
  }
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError
}

export function isUnauthorized(err: unknown): boolean {
  return isApiError(err) && err.status === 401
}

export function isAbortError(err: unknown): boolean {
  return (
    (err instanceof DOMException && err.name === 'AbortError') ||
    (typeof err === 'object' && err !== null && (err as { name?: unknown }).name === 'AbortError')
  )
}

export function isPreconditionFailed(err: unknown): boolean {
  return isApiError(err) && err.status === 412
}

/** 저장된 행위자를 서버가 거절한 오류: 미등록(422/400), 비활성(403), 토큰 불일치(403). */
export function isActorRejected(err: unknown): boolean {
  return (
    isApiError(err) &&
    ((err.status === 400 && err.details.some((d) => d.reason === 'unknown_actor')) ||
      (err.status === 422 && err.details.some((d) => d.reason === 'actor_not_registered')) ||
      (err.status === 403 && err.details.some((d) => d.reason === 'actor_mismatch' || d.reason === 'actor_inactive')))
  )
}

export function isNotFound(err: unknown): boolean {
  return isApiError(err) && err.status === 404
}

export function isForbidden(err: unknown): boolean {
  return isApiError(err) && err.status === 403
}

export function isValidationFailed(err: unknown): boolean {
  return isApiError(err) && err.status === 422
}

export function isDuplicateKey(err: unknown): boolean {
  return isApiError(err) && err.status === 409 && err.details.some((d) => d.reason === 'duplicate_key')
}

export function isActorProtected(err: unknown): boolean {
  return isApiError(err) && err.status === 409 && err.details.some((d) => d.reason === 'protected')
}

export function isActorNotRegistered(err: unknown): boolean {
  return isApiError(err) && err.status === 422 && err.details.some((d) => d.reason === 'actor_not_registered')
}

export function isActorInactive(err: unknown): boolean {
  return isApiError(err) && err.status === 403 && err.details.some((d) => d.reason === 'actor_inactive')
}

/** 이미 승인되거나 거부된 기기 승인 요청을 바꾸려 한 오류(409 conflict, `details[].reason`이 not_pending). */
export function isNotPending(err: unknown): boolean {
  return isApiError(err) && err.status === 409 && err.code === 'conflict' && err.details.some((d) => d.reason === 'not_pending')
}

/** PostgreSQL 전용 기능에 SQLite 백엔드로 접근했을 때(501 not_implemented). */
export function isNotImplemented(err: unknown): boolean {
  return isApiError(err) && err.status === 501
}

/** 사람이 읽을 오류 문구. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError || err instanceof NetworkError || err instanceof ServerUnavailableError) return err.message
  if (err instanceof Error) return err.message
  return String(err)
}

/**
 * 질의 문자열을 만든다. 빈 문자열, null, undefined는 건너뛰고 배열은 같은 이름을 반복한다(AND).
 * 쉼표 OR이 필요하면 호출자가 미리 이어 붙인다.
 */
export function buildQuery(params: QueryParams): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    if (Array.isArray(value)) {
      for (const v of value) search.append(key, v)
    } else {
      search.append(key, String(value))
    }
  }
  const s = search.toString()
  return s ? `?${s}` : ''
}

export interface IssueListFilters {
  project: string | null
  status: readonly string[]
  type: readonly string[]
  priority: readonly string[]
  label: readonly string[]
  /** 주제 ID(문자열)와 none. 쉼표 OR. 대주제 ID는 그 아래 주제의 이슈도 포함한다. */
  topic?: readonly string[]
  /** 마일스톤 ID(문자열)와 none. 쉼표 OR. none은 마일스톤이 없는 이슈다. */
  milestone?: readonly string[]
  /** 검증 상태 필터(none, pending, verified). 배열이면 쉼표 OR. 없으면 거르지 않는다. */
  verification?: VerificationState | readonly VerificationState[]
  /** 'true'면 30일 넘게 활동이 없는 열린 이슈만. 없으면 거르지 않는다. */
  dormant?: 'true'
  q: string
  sort: string
  limit?: number
  offset?: number
}

/** GET /v1/issues 질의. 상태·종류·우선순위는 쉼표 OR, 라벨은 반복 AND다. */
export function issueListQuery(f: IssueListFilters): string {
  return buildQuery({
    project: f.project,
    status: f.status.join(','),
    type: f.type.join(','),
    priority: f.priority.join(','),
    label: f.label,
    topic: f.topic?.join(','),
    milestone: f.milestone?.join(','),
    verification: Array.isArray(f.verification) ? f.verification.join(',') : f.verification,
    dormant: f.dormant,
    q: f.q.trim(),
    sort: f.sort,
    limit: f.limit,
    offset: f.offset,
  })
}

export function headersFor(config: ClientConfig): Record<string, string> {
  const headers: Record<string, string> = {
    'X-Session-Id': config.sessionId,
    'X-Client-Host': config.clientHost,
  }
  if (config.token && config.token.trim() !== '') {
    headers.Authorization = `Bearer ${config.token}`
  }
  if (config.actor !== undefined && config.actor !== '') {
    headers['X-Actor'] = config.actor
  }
  return headers
}

export interface ActorListParams {
  include_inactive?: boolean
}

export interface RecordListParams {
  kind?: readonly string[] | string
  session?: string
  include_archived?: boolean
  limit?: number
  offset?: number
}

export interface SessionListParams {
  project?: string
  actor?: string
  parent?: string
  active?: boolean
  named?: boolean
  waiting?: boolean
  limit?: number
  offset?: number
}

export interface AgendaParams {
  project?: string
  limit?: number
}

export interface EventListParams {
  after?: number
  project?: string
  kind?: string
  limit?: number
}

export interface EventStreamParams {
  after?: number
  project?: string
  kind?: string
  lastEventId?: string
}

export interface WorkSpanListParams {
  limit?: number
  offset?: number
}

export interface CommitLookupParams {
  repo?: string
}

export interface MessageListParams {
  to?: string
  to_role?: string
  unread_by?: string
  issue?: string
  all?: boolean
  limit?: number
  offset?: number
}

export interface RequestOptions {
  query?: QueryParams
  body?: unknown
  /** 이슈의 version. `If-Match: "<version>"`으로 보낸다. */
  ifMatch?: number
  signal?: AbortSignal
}

export type FetchFn = (input: RequestInfo | URL, init?: RequestInit) => Promise<Response>

export class ApiClient {
  private readonly config: ClientConfig
  private readonly fetchFn: FetchFn

  constructor(config: ClientConfig, fetchFn: FetchFn = (input, init) => fetch(input, init)) {
    this.config = config
    this.fetchFn = fetchFn
  }

  get<T>(path: string, query?: QueryParams, signal?: AbortSignal): Promise<T> {
    return this.request<T>('GET', path, { query, signal })
  }

  post<T>(path: string, body: unknown, opts: Omit<RequestOptions, 'body'> = {}): Promise<T> {
    return this.request<T>('POST', path, { ...opts, body })
  }

  patch<T>(path: string, body: unknown, opts: Omit<RequestOptions, 'body'> = {}): Promise<T> {
    return this.request<T>('PATCH', path, { ...opts, body })
  }

  delete<T>(path: string, opts: RequestOptions = {}): Promise<T> {
    return this.request<T>('DELETE', path, opts)
  }

  verifyIssue(key: string, version?: number): Promise<Issue> {
    return this.post<Issue>(`/issues/${key}/verify`, undefined, version !== undefined ? { ifMatch: version } : {})
  }

  unverifyIssue(key: string, version?: number): Promise<Issue> {
    return this.delete<Issue>(`/issues/${key}/verify`, version !== undefined ? { ifMatch: version } : {})
  }

  listActors(params?: ActorListParams, signal?: AbortSignal): Promise<{ items: Actor[] }> {
    return this.get<{ items: Actor[] }>(
      '/actors',
      params?.include_inactive !== undefined ? { include_inactive: params.include_inactive } : undefined,
      signal,
    )
  }

  createActor(body: ActorCreate): Promise<Actor> {
    return this.post<Actor>('/actors', body)
  }

  patchActor(id: string, body: ActorPatch): Promise<Actor> {
    return this.patch<Actor>(`/actors/${encodeURIComponent(id)}`, body)
  }

  listRecords(project: string, params?: RecordListParams, signal?: AbortSignal): Promise<Page<RecordSummary>> {
    const kind = Array.isArray(params?.kind) ? params.kind.join(',') : params?.kind
    return this.get<Page<RecordSummary>>(
      `/projects/${encodeURIComponent(project)}/records`,
      params
        ? {
            kind,
            session: params.session?.trim() || undefined,
            include_archived: params.include_archived,
            limit: params.limit,
            offset: params.offset,
          }
        : undefined,
      signal,
    )
  }

  listSessions(params?: SessionListParams, signal?: AbortSignal): Promise<Page<Session>> {
    return this.get<Page<Session>>('/sessions', params ? { ...params } : undefined, signal)
  }

  getSession(actor: string, sessionId: string, signal?: AbortSignal): Promise<Session> {
    return this.get<Session>(`/sessions/${encodeURIComponent(actor)}/${encodeURIComponent(sessionId)}`, undefined, signal)
  }

  getAgenda(params?: AgendaParams, signal?: AbortSignal): Promise<Agenda> {
    return this.get<Agenda>('/agenda', params ? { ...params } : undefined, signal)
  }

  listEvents(params?: EventListParams, signal?: AbortSignal): Promise<EventListResponse> {
    return this.get<EventListResponse>('/events', params ? { ...params } : undefined, signal)
  }

  listIssueSpans(key: string, params?: WorkSpanListParams, signal?: AbortSignal): Promise<Page<WorkSpan>> {
    return this.get<Page<WorkSpan>>(`/issues/${encodeURIComponent(key)}/spans`, params ? { ...params } : undefined, signal)
  }

  listEpicSpans(key: string, params?: WorkSpanListParams, signal?: AbortSignal): Promise<Page<EpicWorkSpan>> {
    return this.get<Page<EpicWorkSpan>>(`/epics/${encodeURIComponent(key)}/spans`, params ? { ...params } : undefined, signal)
  }

  listSessionSpans(actor: string, sessionId: string, params?: WorkSpanListParams, signal?: AbortSignal): Promise<Page<WorkSpan>> {
    return this.get<Page<WorkSpan>>(
      `/sessions/${encodeURIComponent(actor)}/${encodeURIComponent(sessionId)}/spans`,
      params ? { ...params } : undefined,
      signal,
    )
  }

  lookupCommit(sha: string, params?: CommitLookupParams, signal?: AbortSignal): Promise<CommitLookupResponse> {
    const normalizedSha = sha.trim().toLowerCase()
    const repo = params?.repo?.trim()
    return this.get<CommitLookupResponse>(
      `/commits/${encodeURIComponent(normalizedSha)}`,
      repo ? { repo } : undefined,
      signal,
    )
  }

  listMessages(project: string, params?: MessageListParams, signal?: AbortSignal): Promise<Page<Message>> {
    return this.get<Page<Message>>(
      `/projects/${encodeURIComponent(project)}/messages`,
      params ? { ...params } : undefined,
      signal,
    )
  }

  getMessage(id: number, signal?: AbortSignal): Promise<Message> {
    return this.get<Message>(`/messages/${id}`, undefined, signal)
  }

  ackMessage(id: number, reader: string): Promise<MessageRead> {
    return this.post<MessageRead>(`/messages/${id}/ack`, { reader })
  }

  listPasskeys(signal?: AbortSignal): Promise<{ items: PasskeySummary[] }> {
    return this.get<{ items: PasskeySummary[] }>('/auth/passkeys', undefined, signal)
  }

  beginPasskeyRegister(name?: string): Promise<PasskeyBeginRegisterResponse> {
    return this.post<PasskeyBeginRegisterResponse>('/auth/passkey/register/begin', name !== undefined ? { name } : {})
  }

  finishPasskeyRegister(body: {
    challenge_id: string
    name?: string
    credential: PasskeyRegisterCredentialPayload
  }): Promise<PasskeySummary> {
    return this.post<PasskeySummary>('/auth/passkey/register/finish', body)
  }

  deletePasskey(id: number): Promise<void> {
    return this.delete<void>(`/auth/passkeys/${id}`)
  }

  createAuthLink(body?: { actor?: string; ttl_seconds?: number }): Promise<AuthLinkCreated> {
    return this.post<AuthLinkCreated>('/auth/links', body ?? {})
  }

  async openEventStream(params?: EventStreamParams, signal?: AbortSignal): Promise<Response> {
    const query = buildQuery({
      after: params?.after,
      project: params?.project,
      kind: params?.kind,
    })
    const url = `${this.config.baseUrl}/v1/events/stream${query}`
    const headers: Record<string, string> = {
      ...headersFor(this.config),
      Accept: 'text/event-stream',
    }
    if (params?.lastEventId) headers['Last-Event-ID'] = params.lastEventId

    let res: Response
    try {
      res = await this.fetchFn(url, { method: 'GET', headers, credentials: 'same-origin', signal })
    } catch (e) {
      if (isAbortError(e)) throw e
      throw new NetworkError(e)
    }
    if (!res.ok) return parseErrorResponse(res)
    if (!res.body) throw new ServerUnavailableError(res.status)
    return res
  }

  async request<T>(method: string, path: string, opts: RequestOptions = {}): Promise<T> {
    const url = `${this.config.baseUrl}/v1${path}${buildQuery(opts.query ?? {})}`
    const headers = headersFor(this.config)
    if (opts.body !== undefined) headers['Content-Type'] = 'application/json; charset=utf-8'
    if (opts.ifMatch !== undefined) headers['If-Match'] = `"${opts.ifMatch}"`

    let res: Response
    try {
      res = await this.fetchFn(url, {
        method,
        headers,
        credentials: 'same-origin',
        body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
        signal: opts.signal,
      })
    } catch (e) {
      if (isAbortError(e)) throw e
      throw new NetworkError(e)
    }
    return parseResponse<T>(res)
  }
}

async function parseErrorResponse(res: Response): Promise<never> {
  if (res.status === 502 || res.status === 503 || res.status === 504) throw new ServerUnavailableError(res.status)
  const contentType = res.headers.get('content-type') ?? ''
  if (!contentType.includes('application/json')) throw new ServerUnavailableError(res.status)
  const data: unknown = await res.json()
  const err = (data as { error?: { code?: string; message?: string; details?: ErrorDetail[] } } | null)?.error
  throw new ApiError(res.status, err?.code ?? 'unknown', err?.message ?? `HTTP ${res.status}`, err?.details ?? [])
}

async function parseResponse<T>(res: Response): Promise<T> {
  if (res.status === 204) return undefined as T
  if (!res.ok) return parseErrorResponse(res)
  const contentType = res.headers.get('content-type') ?? ''
  if (!contentType.includes('application/json')) return undefined as T
  return (await res.json()) as T
}

const defaultFetch: FetchFn = (input, init) => fetch(input, init)

async function requestAuth<T>(
  url: string,
  method: 'GET' | 'POST',
  opts: { clientHost?: string; body?: unknown } = {},
  fetchFn: FetchFn = defaultFetch,
): Promise<T> {
  const headers: Record<string, string> = {}
  if (opts.clientHost !== undefined) {
    headers['X-Client-Host'] = opts.clientHost
  }
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json; charset=utf-8'
  }

  let res: Response
  try {
    res = await fetchFn(url, {
      method,
      headers,
      credentials: 'same-origin',
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
    })
  } catch (e) {
    if (isAbortError(e)) throw e
    throw new NetworkError(e)
  }
  return parseResponse<T>(res)
}

/** 현재 브라우저의 웹 인증 세션과 서버 인증 상태를 조회한다. */
export function fetchAuthSession(baseUrl: string, fetchFn?: FetchFn): Promise<AuthSession> {
  return requestAuth<AuthSession>(`${baseUrl}/v1/auth/session`, 'GET', {}, fetchFn)
}

/** 로컬 실행 모드에서 루프백 자동 로그인으로 웹 세션 쿠키를 발급받는다. */
export function loginLocalSession(baseUrl: string, clientHost: string, fetchFn?: FetchFn): Promise<AuthSession> {
  return requestAuth<AuthSession>(`${baseUrl}/v1/auth/local`, 'POST', { clientHost }, fetchFn)
}

/** 1회용 개통·초대·로그인 코드를 소비해 웹 세션 쿠키를 발급받는다. */
export function consumeAuthLink(
  baseUrl: string,
  clientHost: string,
  code: string,
  fetchFn?: FetchFn,
): Promise<AuthSession> {
  return requestAuth<AuthSession>(`${baseUrl}/v1/auth/links/consume`, 'POST', { clientHost, body: { code } }, fetchFn)
}

/** 패스키 로그인 챌린지와 옵션을 요청한다. */
export function beginPasskeyLogin(
  baseUrl: string,
  clientHost: string,
  actor?: string,
  fetchFn?: FetchFn,
): Promise<PasskeyBeginLoginResponse> {
  return requestAuth<PasskeyBeginLoginResponse>(
    `${baseUrl}/v1/auth/passkey/login/begin`,
    'POST',
    { clientHost, body: actor ? { actor } : {} },
    fetchFn,
  )
}

/** 브라우저 패스키 서명 응답을 서버에 검증해 웹 세션 쿠키를 발급받는다. */
export function finishPasskeyLogin(
  baseUrl: string,
  clientHost: string,
  body: { challenge_id: string; credential: PasskeyLoginCredentialPayload },
  fetchFn?: FetchFn,
): Promise<AuthSession> {
  return requestAuth<AuthSession>(`${baseUrl}/v1/auth/passkey/login/finish`, 'POST', { clientHost, body }, fetchFn)
}

/** 현재 브라우저의 웹 세션 쿠키를 폐기하고 로그아웃한다. */
export function logoutWebSession(baseUrl: string, clientHost: string, fetchFn?: FetchFn): Promise<void> {
  return requestAuth<void>(`${baseUrl}/v1/auth/logout`, 'POST', { clientHost }, fetchFn)
}

/** 레거시 Bearer 토큰을 HttpOnly 웹 세션 쿠키로 승격한다. */
export function upgradeLegacyTokenSession(config: ClientConfig, fetchFn?: FetchFn): Promise<AuthSession> {
  return new ApiClient(config, fetchFn).post<AuthSession>('/auth/session/upgrade', {})
}

/** 공용 토큰으로 서버에 선언된 사용자 행위자의 ID를 받는다. 행위자를 정하기 전이라 X-Actor를 보내지 않는다. */
export async function fetchUserActorIds(config: Omit<ClientConfig, 'actor'>, fetchFn?: FetchFn): Promise<string[]> {
  const { items } = await new ApiClient(config, fetchFn).get<{ items: Actor[] }>('/actors')
  return userActorIds(items)
}
