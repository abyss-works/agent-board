import { describe, expect, it } from 'vitest'
import {
  ApiClient,
  ApiError,
  NetworkError,
  ServerUnavailableError,
  beginPasskeyLogin,
  buildQuery,
  consumeAuthLink,
  fetchAuthSession,
  fetchUserActorIds,
  finishPasskeyLogin,
  headersFor,
  isActorInactive,
  isActorNotRegistered,
  isActorProtected,
  isActorRejected,
  isDuplicateKey,
  isForbidden,
  isNotFound,
  isNotImplemented,
  isNotPending,
  isPreconditionFailed,
  isUnauthorized,
  isValidationFailed,
  issueListQuery,
  loginLocalSession,
  logoutWebSession,
  upgradeLegacyTokenSession,
  type ClientConfig,
} from './client'

const config: ClientConfig = {
  baseUrl: '/api/staging',
  token: 'secret-token-0123456789abcdef0123456789',
  actor: 'owner',
  sessionId: 'web-0123456789abcdef',
  clientHost: 'web',
}

interface Captured {
  url: string
  init: RequestInit
}

function fakeFetch(status: number, body: unknown, headers: Record<string, string> = {}) {
  const calls: Captured[] = []
  const fetchFn = async (input: RequestInfo | URL, init?: RequestInit) => {
    calls.push({ url: String(input), init: init ?? {} })
    const text = typeof body === 'string' ? body : JSON.stringify(body)
    return new Response(status === 204 ? null : text, {
      status,
      headers: { 'content-type': 'application/json; charset=utf-8', ...headers },
    })
  }
  return { calls, fetchFn }
}

describe('buildQuery', () => {
  it('빈 값과 undefined를 건너뛰고 배열은 같은 이름을 반복한다', () => {
    expect(buildQuery({ project: 'AGB', q: '', sort: undefined, limit: 20, label: ['api', 'cli'] })).toBe(
      '?project=AGB&limit=20&label=api&label=cli',
    )
  })
  it('값이 없으면 빈 문자열이다', () => {
    expect(buildQuery({})).toBe('')
    expect(buildQuery({ a: undefined, b: null, c: '' })).toBe('')
  })
  it('한글과 공백을 인코딩한다(공백은 +)', () => {
    expect(buildQuery({ q: '설계 api' })).toBe('?q=%EC%84%A4%EA%B3%84+api')
  })
})

describe('issueListQuery', () => {
  it('상태·종류·우선순위는 쉼표 OR, 라벨은 반복 AND로 만든다', () => {
    expect(
      issueListQuery({
        project: 'AGB',
        status: ['backlog', 'doing'],
        type: ['feature'],
        priority: ['P0', 'P1'],
        label: ['api', 'cli'],
        q: '',
        sort: '-updated_at',
        limit: 100,
      }),
    ).toBe('?project=AGB&status=backlog%2Cdoing&type=feature&priority=P0%2CP1&label=api&label=cli&sort=-updated_at&limit=100')
  })
  it('주제 필터는 쉼표 OR로 만들고 비면 생략한다', () => {
    const base = { project: 'AGB', status: [], type: [], priority: [], label: [], q: '', sort: '' }
    expect(issueListQuery({ ...base, topic: ['4', 'none'] })).toBe('?project=AGB&topic=4%2Cnone')
    expect(issueListQuery({ ...base, topic: [] })).toBe('?project=AGB')
  })
  it('마일스톤 필터는 쉼표 OR로 만들고 비면 생략한다', () => {
    const base = { project: 'AGB', status: [], type: [], priority: [], label: [], q: '', sort: '' }
    expect(issueListQuery({ ...base, milestone: ['2'] })).toBe('?project=AGB&milestone=2')
    expect(issueListQuery({ ...base, milestone: ['2', 'none'] })).toBe('?project=AGB&milestone=2%2Cnone')
    expect(issueListQuery({ ...base, milestone: ['none'] })).toBe('?project=AGB&milestone=none')
    expect(issueListQuery({ ...base, milestone: [] })).toBe('?project=AGB')
    expect(issueListQuery(base)).toBe('?project=AGB')
  })
  it('주제와 마일스톤 필터를 함께 쓰면 두 매개변수를 모두 붙인다', () => {
    const base = { project: 'AGB', status: [], type: [], priority: [], label: [], q: '', sort: '' }
    expect(issueListQuery({ ...base, topic: ['4'], milestone: ['2'] })).toBe('?project=AGB&topic=4&milestone=2')
  })
  it('검증 상태 필터는 단일 값과 배열을 쉼표 OR로 붙이고 비면 생략한다', () => {
    const base = { project: 'APP', status: [], type: [], priority: [], label: [], q: '', sort: '' }
    expect(issueListQuery({ ...base, verification: 'pending' })).toBe('?project=APP&verification=pending')
    expect(issueListQuery({ ...base, verification: 'verified' })).toBe('?project=APP&verification=verified')
    expect(issueListQuery({ ...base, verification: ['pending', 'verified'] })).toBe('?project=APP&verification=pending%2Cverified')
    expect(issueListQuery({ ...base, verification: [] })).toBe('?project=APP')
    expect(issueListQuery(base)).toBe('?project=APP')
  })
  it('오래됨 필터는 true일 때만 붙인다', () => {
    const base = { project: 'AGB', status: [], type: [], priority: [], label: [], q: '', sort: '' }
    expect(issueListQuery({ ...base, dormant: 'true' })).toBe('?project=AGB&dormant=true')
    expect(issueListQuery(base)).toBe('?project=AGB')
  })
  it('빈 배열과 전체 프로젝트는 생략한다', () => {
    expect(issueListQuery({ project: null, status: [], type: [], priority: [], label: [], q: '', sort: '' })).toBe('')
  })
})

describe('headersFor', () => {
  it('Bearer 토큰과 추적 헤더 세 개를 만든다', () => {
    expect(headersFor(config)).toEqual({
      Authorization: `Bearer ${config.token}`,
      'X-Actor': 'owner',
      'X-Session-Id': 'web-0123456789abcdef',
      'X-Client-Host': 'web',
    })
  })
})

describe('ApiClient', () => {
  it('GET은 baseUrl + /v1 + 경로 + 질의로 부르고 헤더를 붙인다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0 })
    const client = new ApiClient(config, fetchFn)
    const data = await client.get<{ items: unknown[] }>('/issues', { project: 'AGB', status: 'open' })
    expect(data.items).toEqual([])
    expect(calls[0].url).toBe('/api/staging/v1/issues?project=AGB&status=open')
    expect(calls[0].init.method).toBe('GET')
    const headers = calls[0].init.headers as Record<string, string>
    expect(headers.Authorization).toBe(`Bearer ${config.token}`)
    expect(headers['X-Actor']).toBe('owner')
    expect(headers['X-Session-Id']).toBe('web-0123456789abcdef')
    expect(headers['X-Client-Host']).toBe('web')
    expect(headers['Content-Type']).toBeUndefined()
  })

  it('baseUrl이 빈 문자열이면 같은 출처의 /v1을 부른다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { status: 'ok' })
    const client = new ApiClient({ ...config, baseUrl: '' }, fetchFn)
    await client.get('/board')
    expect(calls[0].url).toBe('/v1/board')
  })

  it('PATCH는 JSON 본문과 If-Match 헤더를 보낸다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { key: 'AGB-1', version: 8 })
    const client = new ApiClient(config, fetchFn)
    await client.patch('/issues/AGB-1', { status: 'doing' }, { ifMatch: 7 })
    expect(calls[0].init.method).toBe('PATCH')
    expect(calls[0].init.body).toBe('{"status":"doing"}')
    const headers = calls[0].init.headers as Record<string, string>
    expect(headers['If-Match']).toBe('"7"')
    expect(headers['Content-Type']).toBe('application/json; charset=utf-8')
  })

  it('POST는 201 응답 본문을 돌려준다', async () => {
    const { calls, fetchFn } = fakeFetch(201, { key: 'AGB-2' })
    const client = new ApiClient(config, fetchFn)
    const created = await client.post<{ key: string }>('/issues', { project: 'AGB', title: 't' })
    expect(created.key).toBe('AGB-2')
    expect(calls[0].init.method).toBe('POST')
  })

  it('DELETE는 If-Match를 보낼 수 있다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { key: 'AGB-1', status: 'deleted' })
    const client = new ApiClient(config, fetchFn)
    await client.delete('/issues/AGB-1', { ifMatch: 3 })
    expect(calls[0].init.method).toBe('DELETE')
    expect((calls[0].init.headers as Record<string, string>)['If-Match']).toBe('"3"')
  })

  it('오류 응답은 code, message, details를 가진 ApiError다', async () => {
    const { fetchFn } = fakeFetch(422, {
      error: {
        code: 'validation_failed',
        message: '요청 값이 규칙에 맞지 않습니다.',
        details: [{ field: 'priority', message: 'P0, P1, P2, P3 중 하나여야 합니다.' }],
      },
    })
    const client = new ApiClient(config, fetchFn)
    const err = await client.post('/issues', {}).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    const apiErr = err as ApiError
    expect(apiErr.status).toBe(422)
    expect(apiErr.code).toBe('validation_failed')
    expect(apiErr.message).toBe('요청 값이 규칙에 맞지 않습니다.')
    expect(apiErr.details).toEqual([{ field: 'priority', message: 'P0, P1, P2, P3 중 하나여야 합니다.' }])
    expect(apiErr.detailFor('priority')).toBe('P0, P1, P2, P3 중 하나여야 합니다.')
    expect(apiErr.detailFor('title')).toBeNull()
  })

  it('412는 precondition_failed로 구분한다', async () => {
    const { fetchFn } = fakeFetch(412, {
      error: { code: 'precondition_failed', message: 'If-Match의 버전이 현재 버전과 다릅니다.' },
    })
    const client = new ApiClient(config, fetchFn)
    const err = await client.patch('/issues/AGB-1', { status: 'done' }, { ifMatch: 1 }).catch((e: unknown) => e)
    expect(isPreconditionFailed(err)).toBe(true)
    expect(isUnauthorized(err)).toBe(false)
    expect((err as ApiError).details).toEqual([])
  })

  it('401은 unauthorized로 구분한다', async () => {
    const { fetchFn } = fakeFetch(401, { error: { code: 'unauthorized', message: '유효한 Bearer 토큰이 필요합니다.' } })
    const client = new ApiClient(config, fetchFn)
    const err = await client.get('/projects').catch((e: unknown) => e)
    expect(isUnauthorized(err)).toBe(true)
    expect(isPreconditionFailed(err)).toBe(false)
  })

  it('fetch 자체가 실패하면 NetworkError다', async () => {
    const client = new ApiClient(config, async () => {
      throw new TypeError('Failed to fetch')
    })
    const err = await client.get('/projects').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(NetworkError)
  })

  it('502와 JSON이 아닌 응답은 ServerUnavailableError다', async () => {
    const gateway = fakeFetch(502, { error: { code: 'upstream_unavailable', message: '연결할 수 없습니다.' } })
    const err1 = await new ApiClient(config, gateway.fetchFn).get('/projects').catch((e: unknown) => e)
    expect(err1).toBeInstanceOf(ServerUnavailableError)
    expect((err1 as ServerUnavailableError).status).toBe(502)

    const html = fakeFetch(500, '<html>Internal Server Error</html>', { 'content-type': 'text/html' })
    const err2 = await new ApiClient(config, html.fetchFn).get('/projects').catch((e: unknown) => e)
    expect(err2).toBeInstanceOf(ServerUnavailableError)
  })

  it('AbortSignal을 fetch에 넘긴다', async () => {
    const { calls, fetchFn } = fakeFetch(200, {})
    const client = new ApiClient(config, fetchFn)
    const ctrl = new AbortController()
    await client.get('/board', undefined, ctrl.signal)
    expect(calls[0].init.signal).toBe(ctrl.signal)
  })

  it('verifyIssue는 POST /v1/issues/{key}/verify를 호출하고 version이 있으면 If-Match를 보낸다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { key: 'APP-1', verification_state: 'verified', version: 2 })
    const client = new ApiClient(config, fetchFn)
    await client.verifyIssue('APP-1', 1)
    expect(calls[0].url).toBe('/api/staging/v1/issues/APP-1/verify')
    expect(calls[0].init.method).toBe('POST')
    expect((calls[0].init.headers as Record<string, string>)['If-Match']).toBe('"1"')

    await client.verifyIssue('APP-1')
    expect((calls[1].init.headers as Record<string, string>)['If-Match']).toBeUndefined()
  })

  it('unverifyIssue는 DELETE /v1/issues/{key}/verify를 호출하고 version이 있으면 If-Match를 보낸다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { key: 'APP-1', verification_state: 'pending', version: 3 })
    const client = new ApiClient(config, fetchFn)
    await client.unverifyIssue('APP-1', 2)
    expect(calls[0].url).toBe('/api/staging/v1/issues/APP-1/verify')
    expect(calls[0].init.method).toBe('DELETE')
    expect((calls[0].init.headers as Record<string, string>)['If-Match']).toBe('"2"')

    await client.unverifyIssue('APP-1')
    expect((calls[1].init.headers as Record<string, string>)['If-Match']).toBeUndefined()
  })
})

describe('기기 승인 오류 분류', () => {
  it('404는 대상이 없는 오류다', async () => {
    const { fetchFn } = fakeFetch(404, { error: { code: 'not_found', message: '대상이 없습니다.' } })
    const err = await new ApiClient(config, fetchFn).get('/device-authorizations/BDFG-HJKL').catch((e: unknown) => e)
    expect(isNotFound(err)).toBe(true)
    expect(isNotPending(err)).toBe(false)
  })

  it('409 conflict의 reason이 not_pending이면 대기 중이 아닌 요청을 바꾼 오류다', async () => {
    const { fetchFn } = fakeFetch(409, {
      error: { code: 'conflict', message: '이미 승인되거나 거부된 요청입니다.', details: [{ reason: 'not_pending' }] },
    })
    const err = await new ApiClient(config, fetchFn)
      .patch('/device-authorizations/BDFG-HJKL', { status: 'approved' })
      .catch((e: unknown) => e)
    expect(isNotPending(err)).toBe(true)
    expect(isNotFound(err)).toBe(false)
    expect((err as ApiError).details).toEqual([{ reason: 'not_pending' }])
  })

  it('다른 409 reason은 대기 중이 아닌 요청을 바꾼 오류가 아니다', async () => {
    const { fetchFn } = fakeFetch(409, {
      error: { code: 'conflict', message: '프로젝트 키가 이미 있습니다.', details: [{ reason: 'duplicate_key' }] },
    })
    const err = await new ApiClient(config, fetchFn).post('/projects', { key: 'AGB', name: 'x' }).catch((e: unknown) => e)
    expect(isNotPending(err)).toBe(false)
  })

  it('reason이 없는 409와 reason만 같은 다른 상태 코드는 대기 중이 아닌 요청을 바꾼 오류가 아니다', () => {
    expect(isNotPending(new ApiError(409, 'conflict', '충돌'))).toBe(false)
    expect(isNotPending(new ApiError(422, 'validation_failed', '검사 실패', [{ reason: 'not_pending' }]))).toBe(false)
    expect(isNotPending(new ApiError(409, 'precondition_failed', '다름', [{ reason: 'not_pending' }]))).toBe(false)
  })

  it('ApiError가 아닌 값은 모두 거짓이다', () => {
    for (const value of [new Error('x'), new NetworkError(), new ServerUnavailableError(502), 'not_found', null, undefined]) {
      expect(isNotFound(value)).toBe(false)
      expect(isNotPending(value)).toBe(false)
    }
  })
})

describe('fetchUserActorIds', () => {
  it('X-Actor 없이 /v1/actors를 불러 사용자 행위자 ID만 돌려준다', async () => {
    const { calls, fetchFn } = fakeFetch(200, {
      items: [
        { id: 'me', kind: 'user', active: true },
        { id: 'claude', kind: 'agent', active: true },
      ],
    })
    const ids = await fetchUserActorIds({ baseUrl: '', token: config.token, sessionId: config.sessionId, clientHost: 'web' }, fetchFn)
    expect(ids).toEqual(['me'])
    expect(calls[0].url).toBe('/v1/actors')
    const headers = calls[0].init.headers as Record<string, string>
    expect(headers).not.toHaveProperty('X-Actor')
    expect(headers.Authorization).toBe(`Bearer ${config.token}`)
    expect(headers['X-Session-Id']).toBe(config.sessionId)
  })
  it('401이면 ApiError를 던진다', async () => {
    const { fetchFn } = fakeFetch(401, { error: { code: 'unauthorized', message: 'x' } })
    await expect(fetchUserActorIds({ baseUrl: '', token: 't', sessionId: 's', clientHost: 'web' }, fetchFn)).rejects.toSatisfy(isUnauthorized)
  })
})

describe('isActorRejected', () => {
  const apiError = (status: number, code: string, reason: string) =>
    new ApiError(status, code, 'x', [{ field: 'X-Actor', reason, message: 'x' }])
  it('선언되지 않은 행위자(400/422), 비활성 행위자(403), 토큰·행위자 불일치(403)만 참이다', () => {
    expect(isActorRejected(apiError(400, 'bad_request', 'unknown_actor'))).toBe(true)
    expect(isActorRejected(apiError(422, 'validation_failed', 'actor_not_registered'))).toBe(true)
    expect(isActorRejected(apiError(403, 'forbidden', 'actor_inactive'))).toBe(true)
    expect(isActorRejected(apiError(403, 'forbidden', 'actor_mismatch'))).toBe(true)
  })
  it('다른 오류는 거짓이다', () => {
    expect(isActorRejected(apiError(400, 'bad_request', 'missing_header'))).toBe(false)
    expect(isActorRejected(apiError(403, 'forbidden', 'user_only'))).toBe(false)
    expect(isActorRejected(new ApiError(401, 'unauthorized', 'x'))).toBe(false)
    expect(isActorRejected(new Error('x'))).toBe(false)
  })
})

describe('액터 레지스트리 및 기록 세션 필터 API 호출', () => {
  it('listActors는 기본 GET /v1/actors와 include_inactive=true 질의를 지원한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, {
      items: [{ id: 'alice', kind: 'user', active: true }],
    })
    const client = new ApiClient(config, fetchFn)
    const activeOnly = await client.listActors()
    expect(activeOnly.items).toHaveLength(1)
    expect(calls[0].url).toBe('/api/staging/v1/actors')

    await client.listActors({ include_inactive: true })
    expect(calls[1].url).toBe('/api/staging/v1/actors?include_inactive=true')
  })

  it('createActor는 POST /v1/actors로 id와 kind를 보낸다', async () => {
    const { calls, fetchFn } = fakeFetch(201, { id: 'codex', kind: 'agent', active: true })
    const client = new ApiClient(config, fetchFn)
    const created = await client.createActor({ id: 'codex', kind: 'agent' })
    expect(created).toEqual({ id: 'codex', kind: 'agent', active: true })
    expect(calls[0].url).toBe('/api/staging/v1/actors')
    expect(calls[0].init.method).toBe('POST')
    expect(calls[0].init.body).toBe('{"id":"codex","kind":"agent"}')
  })

  it('patchActor는 PATCH /v1/actors/{id}로 active 상태를 전환한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { id: 'codex', kind: 'agent', active: false })
    const client = new ApiClient(config, fetchFn)
    const updated = await client.patchActor('codex', { active: false })
    expect(updated.active).toBe(false)
    expect(calls[0].url).toBe('/api/staging/v1/actors/codex')
    expect(calls[0].init.method).toBe('PATCH')
    expect(calls[0].init.body).toBe('{"active":false}')
  })

  it('listRecords는 GET /v1/projects/{key}/records에 session과 kind 질의를 붙여 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    const client = new ApiClient(config, fetchFn)
    await client.listRecords('DEMO', {
      session: 'claude/sess-42',
      kind: ['decision', 'report'],
      include_archived: true,
      limit: 100,
      offset: 0,
    })
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].url).toBe(
      '/api/staging/v1/projects/DEMO/records?kind=decision%2Creport&session=claude%2Fsess-42&include_archived=true&limit=100&offset=0',
    )
  })

  it('액터 레지스트리 오류 코드와 reason을 정확히 분류한다', () => {
    const dup = new ApiError(409, 'conflict', '이미 등록된 행위자 ID입니다.', [{ field: 'id', reason: 'duplicate_key' }])
    const prot = new ApiError(409, 'conflict', '보호된 행위자입니다.', [{ field: 'actor', reason: 'protected' }])
    const unreg = new ApiError(422, 'validation_failed', '사전 등록되지 않은 행위자입니다.', [
      { field: 'actor', reason: 'actor_not_registered' },
    ])
    const inactive = new ApiError(403, 'forbidden', '비활성화된 행위자입니다.', [{ field: 'actor', reason: 'actor_inactive' }])

    expect(isDuplicateKey(dup)).toBe(true)
    expect(isActorProtected(dup)).toBe(false)
    expect(isActorProtected(prot)).toBe(true)
    expect(isDuplicateKey(prot)).toBe(false)
    expect(isActorNotRegistered(unreg)).toBe(true)
    expect(isValidationFailed(unreg)).toBe(true)
    expect(isActorInactive(inactive)).toBe(true)
    expect(isForbidden(inactive)).toBe(true)
    expect(isActorInactive(unreg)).toBe(false)
  })
})

describe('세션 API 호출', () => {
  it('listSessions는 질의 매개변수를 붙여 GET /v1/sessions를 부른다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    const client = new ApiClient(config, fetchFn)
    const res = await client.listSessions({
      project: 'APP',
      actor: 'agent-a',
      parent: 'agent-a/root-1',
      active: true,
      named: true,
      waiting: false,
      limit: 100,
      offset: 10,
    })
    expect(res.total).toBe(0)
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].url).toBe(
      '/api/staging/v1/sessions?project=APP&actor=agent-a&parent=agent-a%2Froot-1&active=true&named=true&waiting=false&limit=100&offset=10',
    )
  })

  it('listSessions는 매개변수가 없으면 질의 없이 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    const client = new ApiClient(config, fetchFn)
    await client.listSessions()
    expect(calls[0].url).toBe('/api/staging/v1/sessions')
  })

  it('getSession은 actor와 session_id를 URL 인코딩해 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { actor: 'agent-a', session_id: 'sess.1+a' })
    const client = new ApiClient(config, fetchFn)
    await client.getSession('agent-a', 'sess.1+a')
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].url).toBe('/api/staging/v1/sessions/agent-a/sess.1%2Ba')
  })

  it('getAgenda는 project와 limit을 붙여 GET /v1/agenda를 부른다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { generated_at: '2026-10-17T07:00:00.000Z', projects: [] })
    const client = new ApiClient(config, fetchFn)
    await client.getAgenda({ project: 'APP', limit: 50 })
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].url).toBe('/api/staging/v1/agenda?project=APP&limit=50')
  })

  it('getAgenda는 매개변수가 없으면 질의 없이 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { generated_at: '2026-10-17T07:00:00.000Z', projects: [] })
    const client = new ApiClient(config, fetchFn)
    await client.getAgenda()
    expect(calls[0].url).toBe('/api/staging/v1/agenda')
  })
})

describe('이벤트 API 호출', () => {
  it('listEvents는 after, project, kind, limit 질의를 직렬화해 GET /v1/events를 부른다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], next_after: 10 })
    const client = new ApiClient(config, fetchFn)
    const res = await client.listEvents({ after: 0, project: 'AGB', kind: 'issue.,claim.', limit: 50 })
    expect(res).toEqual({ items: [], next_after: 10 })
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].url).toBe('/api/staging/v1/events?after=0&project=AGB&kind=issue.%2Cclaim.&limit=50')
  })

  it('listEvents는 매개변수가 없으면 질의 없이 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], next_after: 0 })
    const client = new ApiClient(config, fetchFn)
    await client.listEvents()
    expect(calls[0].url).toBe('/api/staging/v1/events')
  })

  it('openEventStream은 인증·추적 헤더와 Accept·Last-Event-ID를 보내고 lastEventId는 질의에서 뺀다', async () => {
    const calls: Captured[] = []
    const client = new ApiClient(config, async (input, init) => {
      calls.push({ url: String(input), init: init ?? {} })
      return new Response(new ReadableStream(), {
        status: 200,
        headers: { 'content-type': 'text/event-stream' },
      })
    })
    const ctrl = new AbortController()
    const res = await client.openEventStream(
      { after: 5, project: 'AGB', kind: 'issue.', lastEventId: '42' },
      ctrl.signal,
    )
    expect(res.ok).toBe(true)
    expect(calls[0].url).toBe('/api/staging/v1/events/stream?after=5&project=AGB&kind=issue.')
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].init.signal).toBe(ctrl.signal)
    expect(calls[0].init.headers).toEqual({
      Authorization: `Bearer ${config.token}`,
      'X-Actor': 'owner',
      'X-Session-Id': config.sessionId,
      'X-Client-Host': 'web',
      Accept: 'text/event-stream',
      'Last-Event-ID': '42',
    })
  })

  it('openEventStream은 401 JSON 오류를 ApiError로, 503과 비-JSON 오류를 ServerUnavailableError로 던진다', async () => {
    const unauth = fakeFetch(401, { error: { code: 'unauthorized', message: '유효하지 않은 토큰' } })
    const err401 = await new ApiClient(config, unauth.fetchFn).openEventStream().catch((e: unknown) => e)
    expect(err401).toBeInstanceOf(ApiError)
    expect(isUnauthorized(err401)).toBe(true)

    const down = fakeFetch(503, { error: { code: 'shutting_down', message: '종료 중' } })
    const err503 = await new ApiClient(config, down.fetchFn).openEventStream().catch((e: unknown) => e)
    expect(err503).toBeInstanceOf(ServerUnavailableError)
    expect((err503 as ServerUnavailableError).status).toBe(503)

    const html = fakeFetch(500, '<html>error</html>', { 'content-type': 'text/html' })
    const err500 = await new ApiClient(config, html.fetchFn).openEventStream().catch((e: unknown) => e)
    expect(err500).toBeInstanceOf(ServerUnavailableError)
  })

  it('openEventStream은 AbortError를 그대로 던지고, 다른 fetch 예외는 NetworkError를, 빈 body는 ServerUnavailableError를 던진다', async () => {
    const abortErr = new DOMException('Aborted', 'AbortError')
    const abortedClient = new ApiClient(config, async () => {
      throw abortErr
    })
    await expect(abortedClient.openEventStream()).rejects.toBe(abortErr)

    const plainAbortErr = Object.assign(new Error('Aborted'), { name: 'AbortError' })
    const plainAbortedClient = new ApiClient(config, async () => {
      throw plainAbortErr
    })
    await expect(plainAbortedClient.openEventStream()).rejects.toBe(plainAbortErr)

    const netClient = new ApiClient(config, async () => {
      throw new TypeError('Failed to fetch')
    })
    await expect(netClient.openEventStream()).rejects.toBeInstanceOf(NetworkError)

    const emptyBodyClient = new ApiClient(config, async () => new Response(null, { status: 200 }))
    await expect(emptyBodyClient.openEventStream()).rejects.toBeInstanceOf(ServerUnavailableError)
  })

  it('작업 구간과 커밋 역조회 엔드포인트를 올바른 경로와 질의로 호출한다', async () => {
    const issueFake = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    await new ApiClient(config, issueFake.fetchFn).listIssueSpans('DEMO-1', { limit: 25, offset: 5 })
    expect(issueFake.calls[0].url).toBe('/api/staging/v1/issues/DEMO-1/spans?limit=25&offset=5')
    expect(issueFake.calls[0].init.method).toBe('GET')

    const epicFake = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    await new ApiClient(config, epicFake.fetchFn).listEpicSpans('DEMO-E1', { limit: 100 })
    expect(epicFake.calls[0].url).toBe('/api/staging/v1/epics/DEMO-E1/spans?limit=100')

    const sessionFake = fakeFetch(200, { items: [], total: 0, limit: 30, offset: 0 })
    await new ApiClient(config, sessionFake.fetchFn).listSessionSpans('claude', 'sess/alpha 1', { limit: 30 })
    expect(sessionFake.calls[0].url).toBe('/api/staging/v1/sessions/claude/sess%2Falpha%201/spans?limit=30')

    const commitFake = fakeFetch(200, { sha: '1111111', items: [], total: 0 })
    await new ApiClient(config, commitFake.fetchFn).lookupCommit('1111111', { repo: 'github.com/example/demo' })
    expect(commitFake.calls[0].url).toBe('/api/staging/v1/commits/1111111?repo=github.com%2Fexample%2Fdemo')
  })

  it('lookupCommit은 대문자·공백 포함 SHA를 소문자로 정규화하고 repo 공백을 제거한다', async () => {
    const commitFake = fakeFetch(200, { sha: '059a05fb', items: [], total: 0 })
    const client = new ApiClient({ ...config, baseUrl: '' }, commitFake.fetchFn)

    await client.lookupCommit(' 059A05FB ', { repo: ' github.com/org/repo ' })
    expect(commitFake.calls[0].url).toBe('/v1/commits/059a05fb?repo=github.com%2Forg%2Frepo')
    expect(commitFake.calls[0].init.method).toBe('GET')

    await client.lookupCommit(' 059A05FB ', { repo: '   ' })
    expect(commitFake.calls[1].url).toBe('/v1/commits/059a05fb')
  })

  it('501 not_implemented 오류를 isNotImplemented로 판별한다', async () => {
    const fake = fakeFetch(501, {
      error: {
        code: 'not_implemented',
        message: '작업 구간 API는 PostgreSQL 저장소에서만 지원합니다.',
        details: [{ reason: 'postgres_required', message: 'PostgreSQL 백엔드가 필요합니다.' }],
      },
    })
    const err = await new ApiClient(config, fake.fetchFn).listIssueSpans('DEMO-1').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(isNotImplemented(err)).toBe(true)
    expect(isNotImplemented(new ApiError(500, 'internal', '오류'))).toBe(false)
  })
})

describe('메시지 API 호출', () => {
  it('listMessages는 프로젝트 경로와 필터 질의로 GET /v1/projects/{project}/messages를 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    const client = new ApiClient(config, fetchFn)
    const ctrl = new AbortController()

    const res = await client.listMessages(
      'APP',
      {
        to: 'reviewer',
        to_role: 'main',
        unread_by: 'owner',
        issue: 'APP-12',
        all: true,
        limit: 100,
        offset: 20,
      },
      ctrl.signal,
    )

    expect(res.total).toBe(0)
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].init.signal).toBe(ctrl.signal)
    expect(calls[0].url).toBe(
      '/api/staging/v1/projects/APP/messages?to=reviewer&to_role=main&unread_by=owner&issue=APP-12&all=true&limit=100&offset=20',
    )
  })

  it('listMessages는 매개변수가 없으면 질의 없이 호출한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { items: [], total: 0, limit: 50, offset: 0 })
    const client = new ApiClient(config, fetchFn)
    await client.listMessages('PROJ')
    expect(calls[0].url).toBe('/api/staging/v1/projects/PROJ/messages')
  })

  it('getMessage는 GET /v1/messages/{id}를 호출하고 AbortSignal을 전달한다', async () => {
    const { calls, fetchFn } = fakeFetch(200, { id: 42, project: 'APP', title: '안내', state: 'active' })
    const client = new ApiClient(config, fetchFn)
    const ctrl = new AbortController()

    const msg = await client.getMessage(42, ctrl.signal)
    expect(msg.id).toBe(42)
    expect(calls[0].init.method).toBe('GET')
    expect(calls[0].init.signal).toBe(ctrl.signal)
    expect(calls[0].url).toBe('/api/staging/v1/messages/42')
  })

  it('ackMessage는 POST /v1/messages/{id}/ack에 reader 본문을 보낸다', async () => {
    const { calls, fetchFn } = fakeFetch(200, {
      message_id: 42,
      reader: 'owner',
      read_at: '2026-12-07T09:00:00.000Z',
      read_by: 'owner',
      read_session: 'web-0123456789abcdef',
      read_host: 'web',
    })
    const client = new ApiClient(config, fetchFn)

    const read = await client.ackMessage(42, 'owner')
    expect(read.message_id).toBe(42)
    expect(read.reader).toBe('owner')
    expect(calls[0].init.method).toBe('POST')
    expect(calls[0].url).toBe('/api/staging/v1/messages/42/ack')
    expect(calls[0].init.body).toBe('{"reader":"owner"}')
  })
})

describe('쿠키 세션과 웹 인증 API 호출', () => {
  const cookieConfig: ClientConfig = {
    baseUrl: '/api',
    actor: 'owner',
    sessionId: 'web-0123456789abcdef',
    clientHost: 'web',
  }

  const sessionFixture = {
    authenticated: true,
    actor: 'owner',
    session_id: 7,
    expires_at: '2027-03-07T00:00:00Z',
    has_passkey: true,
    passkey_count: 1,
    local_mode: false,
    needs_setup: false,
    passkey_available: true,
  }

  it('쿠키 모드에서 token이 비어 있으면 Authorization 헤더를 빼고 same-origin credentials를 보낸다', async () => {
    expect(headersFor(cookieConfig)).toEqual({
      'X-Actor': 'owner',
      'X-Session-Id': 'web-0123456789abcdef',
      'X-Client-Host': 'web',
    })
    expect(headersFor({ ...cookieConfig, token: null })).not.toHaveProperty('Authorization')
    expect(headersFor({ ...cookieConfig, token: '' })).not.toHaveProperty('Authorization')

    const { calls, fetchFn } = fakeFetch(200, { items: [] })
    const client = new ApiClient(cookieConfig, fetchFn)
    await client.get('/projects')
    expect(calls[0].init.credentials).toBe('same-origin')
    expect(calls[0].init.headers as Record<string, string>).not.toHaveProperty('Authorization')

    const streamCalls: Captured[] = []
    const streamClient = new ApiClient(cookieConfig, async (input, init) => {
      streamCalls.push({ url: String(input), init: init ?? {} })
      return new Response(new ReadableStream(), {
        status: 200,
        headers: { 'content-type': 'text/event-stream' },
      })
    })
    await streamClient.openEventStream()
    expect(streamCalls[0].init.credentials).toBe('same-origin')
    expect(streamCalls[0].init.headers as Record<string, string>).not.toHaveProperty('Authorization')
  })

  it('사전 인증 독립 함수는 same-origin 쿠키와 X-Client-Host 헤더로 요청한다', async () => {
    const sessionFake = fakeFetch(200, sessionFixture)
    const session = await fetchAuthSession('/api', sessionFake.fetchFn)
    expect(session.actor).toBe('owner')
    expect(sessionFake.calls[0].url).toBe('/api/v1/auth/session')
    expect(sessionFake.calls[0].init.method).toBe('GET')
    expect(sessionFake.calls[0].init.credentials).toBe('same-origin')

    const localFake = fakeFetch(200, { ...sessionFixture, local_mode: true })
    await loginLocalSession('/api', 'web', localFake.fetchFn)
    expect(localFake.calls[0].url).toBe('/api/v1/auth/local')
    expect(localFake.calls[0].init.method).toBe('POST')
    expect(localFake.calls[0].init.credentials).toBe('same-origin')
    expect((localFake.calls[0].init.headers as Record<string, string>)['X-Client-Host']).toBe('web')

    const consumeFake = fakeFetch(200, sessionFixture)
    await consumeAuthLink('/api', 'web', 'agbl_code123', consumeFake.fetchFn)
    expect(consumeFake.calls[0].url).toBe('/api/v1/auth/links/consume')
    expect(consumeFake.calls[0].init.method).toBe('POST')
    expect(consumeFake.calls[0].init.credentials).toBe('same-origin')
    expect((consumeFake.calls[0].init.headers as Record<string, string>)['X-Client-Host']).toBe('web')
    expect(consumeFake.calls[0].init.body).toBe('{"code":"agbl_code123"}')

    const beginFake = fakeFetch(200, { challenge_id: 'ch-1', publicKey: { challenge: 'YWJj' } })
    await beginPasskeyLogin('/api', 'web', 'owner', beginFake.fetchFn)
    expect(beginFake.calls[0].url).toBe('/api/v1/auth/passkey/login/begin')
    expect(beginFake.calls[0].init.body).toBe('{"actor":"owner"}')
    expect(beginFake.calls[0].init.credentials).toBe('same-origin')

    const finishFake = fakeFetch(200, sessionFixture)
    await finishPasskeyLogin(
      '/api',
      'web',
      {
        challenge_id: 'ch-1',
        credential: {
          id: 'c1',
          rawId: 'c1',
          type: 'public-key',
          response: { clientDataJSON: 'YQ', authenticatorData: 'Yg', signature: 'Yw' },
        },
      },
      finishFake.fetchFn,
    )
    expect(finishFake.calls[0].url).toBe('/api/v1/auth/passkey/login/finish')
    expect(finishFake.calls[0].init.credentials).toBe('same-origin')
    expect((finishFake.calls[0].init.headers as Record<string, string>)['X-Client-Host']).toBe('web')

    const logoutFake = fakeFetch(204, null)
    await logoutWebSession('/api', 'web', logoutFake.fetchFn)
    expect(logoutFake.calls[0].url).toBe('/api/v1/auth/logout')
    expect(logoutFake.calls[0].init.method).toBe('POST')
    expect(logoutFake.calls[0].init.credentials).toBe('same-origin')
    expect((logoutFake.calls[0].init.headers as Record<string, string>)['X-Client-Host']).toBe('web')

    const upgradeFake = fakeFetch(200, sessionFixture)
    await upgradeLegacyTokenSession(config, upgradeFake.fetchFn)
    expect(upgradeFake.calls[0].url).toBe('/api/staging/v1/auth/session/upgrade')
    expect(upgradeFake.calls[0].init.method).toBe('POST')
    expect(upgradeFake.calls[0].init.credentials).toBe('same-origin')
    expect((upgradeFake.calls[0].init.headers as Record<string, string>).Authorization).toBe(`Bearer ${config.token}`)
  })

  it('ApiClient의 패스키·1회용 링크 관리 메서드가 올바른 경로와 본문을 보낸다', async () => {
    const listFake = fakeFetch(200, {
      items: [
        {
          id: 1,
          actor: 'owner',
          credential_id: 'cred-1',
          name: 'Workstation',
          transports: ['internal'],
          created_at: '2026-12-07T00:00:00Z',
          last_used_at: null,
        },
      ],
    })
    const passkeys = await new ApiClient(cookieConfig, listFake.fetchFn).listPasskeys()
    expect(passkeys.items).toHaveLength(1)
    expect(listFake.calls[0].url).toBe('/api/v1/auth/passkeys')
    expect(listFake.calls[0].init.method).toBe('GET')
    expect(listFake.calls[0].init.credentials).toBe('same-origin')

    const regBeginFake = fakeFetch(200, {
      challenge_id: 'reg-1',
      publicKey: {
        challenge: 'YWJj',
        rp: { name: 'agent-board' },
        user: { id: 'dXNlcg', name: 'owner', displayName: 'owner' },
        pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
      },
    })
    await new ApiClient(cookieConfig, regBeginFake.fetchFn).beginPasskeyRegister('Laptop')
    expect(regBeginFake.calls[0].url).toBe('/api/v1/auth/passkey/register/begin')
    expect(regBeginFake.calls[0].init.body).toBe('{"name":"Laptop"}')

    const regFinishFake = fakeFetch(201, {
      id: 2,
      actor: 'owner',
      credential_id: 'cred-2',
      name: 'Laptop',
      transports: ['internal'],
      created_at: '2026-12-07T00:00:00Z',
      last_used_at: null,
    })
    await new ApiClient(cookieConfig, regFinishFake.fetchFn).finishPasskeyRegister({
      challenge_id: 'reg-1',
      name: 'Laptop',
      credential: {
        id: 'cred-2',
        rawId: 'cred-2',
        type: 'public-key',
        transports: ['internal'],
        response: { clientDataJSON: 'YQ', attestationObject: 'Yg' },
      },
    })
    expect(regFinishFake.calls[0].url).toBe('/api/v1/auth/passkey/register/finish')

    const deleteFake = fakeFetch(204, null)
    await new ApiClient(cookieConfig, deleteFake.fetchFn).deletePasskey(1)
    expect(deleteFake.calls[0].url).toBe('/api/v1/auth/passkeys/1')
    expect(deleteFake.calls[0].init.method).toBe('DELETE')

    const linkFake = fakeFetch(201, {
      id: 9,
      actor: 'alice',
      kind: 'invite',
      code: 'agbl_invite1',
      path: '/?login=agbl_invite1',
      expires_at: '2026-12-07T00:15:00Z',
      created_by: 'owner',
    })
    const created = await new ApiClient(cookieConfig, linkFake.fetchFn).createAuthLink({
      actor: 'alice',
      ttl_seconds: 900,
    })
    expect(created.code).toBe('agbl_invite1')
    expect(linkFake.calls[0].url).toBe('/api/v1/auth/links')
    expect(linkFake.calls[0].init.method).toBe('POST')
    expect(linkFake.calls[0].init.body).toBe('{"actor":"alice","ttl_seconds":900}')
  })

  it('fetchAuthSession은 auth_mode가 none인 무인증 세션 응답을 그대로 반환한다', async () => {
    const noAuthFake = fakeFetch(200, {
      ...sessionFixture,
      session_id: null,
      expires_at: null,
      has_passkey: false,
      passkey_count: 0,
      local_mode: false,
      auth_mode: 'none',
      passkey_available: false,
    })
    const session = await fetchAuthSession('/api', noAuthFake.fetchFn)
    expect(session.authenticated).toBe(true)
    expect(session.actor).toBe('owner')
    expect(session.auth_mode).toBe('none')
    expect(session.local_mode).toBe(false)
  })
})
