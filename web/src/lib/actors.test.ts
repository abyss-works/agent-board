import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { actorMutationErrorMessage, canSwitchActor, isProtectedActor, isValidActorId, resolveActor, userActorIds } from './actors'

describe('userActorIds', () => {
  it('kind가 user이고 활성인 행위자의 ID만 선언 순서대로 돌려준다', () => {
    expect(
      userActorIds([
        { id: 'me', kind: 'user', active: true },
        { id: 'claude', kind: 'agent', active: true },
        { id: 'retired', kind: 'user', active: false },
        { id: 'boss', kind: 'user', active: true },
      ]),
    ).toEqual(['me', 'boss'])
  })
  it('목록이 비면 빈 배열이다', () => {
    expect(userActorIds([])).toEqual([])
  })
})

describe('resolveActor', () => {
  it('사용자 행위자가 없으면 none이다', () => {
    expect(resolveActor([], [null])).toEqual({ kind: 'none' })
    expect(resolveActor([], ['owner'])).toEqual({ kind: 'none' })
  })
  it('하나뿐이면 그것을 쓴다', () => {
    expect(resolveActor(['me'], [null])).toEqual({ kind: 'use', actor: 'me' })
    expect(resolveActor(['me'], ['owner'])).toEqual({ kind: 'use', actor: 'me' })
  })
  it('여럿이고 선호하는 값이 없으면 고르게 한다', () => {
    expect(resolveActor(['me', 'boss'], [null])).toEqual({ kind: 'choose', users: ['me', 'boss'] })
  })
  it('선호하는 값이 목록에 있으면 그것을 쓴다', () => {
    expect(resolveActor(['owner', 'boss'], ['boss'])).toEqual({ kind: 'use', actor: 'boss' })
    expect(resolveActor(['owner', 'boss'], ['owner'])).toEqual({ kind: 'use', actor: 'owner' })
  })
  it('앞선 선호값이 목록에 없으면 다음 선호값을 쓴다', () => {
    // 마지막으로 쓴 행위자가 서버에서 빠졌어도 owner가 있으면 묻지 않는다.
    expect(resolveActor(['owner', 'boss'], ['gone', 'owner'])).toEqual({ kind: 'use', actor: 'owner' })
    expect(resolveActor(['owner', 'boss'], ['boss', 'owner'])).toEqual({ kind: 'use', actor: 'boss' })
  })
  it('선호값이 모두 목록에 없으면 고르게 한다', () => {
    expect(resolveActor(['me', 'boss'], ['owner'])).toEqual({ kind: 'choose', users: ['me', 'boss'] })
  })
})

describe('canSwitchActor', () => {
  it('사용자 행위자가 둘 이상일 때만 바꿀 수 있다', () => {
    expect(canSwitchActor([])).toBe(false)
    expect(canSwitchActor(['me'])).toBe(false)
    expect(canSwitchActor(['me', 'boss'])).toBe(true)
  })
})

describe('isValidActorId / isProtectedActor / actorMutationErrorMessage', () => {
  it('행위자 ID는 영문 소문자와 숫자 1~32자만 허용한다', () => {
    expect(isValidActorId('claude')).toBe(true)
    expect(isValidActorId('agent2')).toBe(true)
    expect(isValidActorId('')).toBe(false)
    expect(isValidActorId('Agent')).toBe(false)
    expect(isValidActorId('agent-1')).toBe(false)
    expect(isValidActorId('a'.repeat(33))).toBe(false)
  })

  it('호출자 본인과 system 행위자는 보호 대상으로 판정한다', () => {
    expect(isProtectedActor('system', 'alice')).toBe(true)
    expect(isProtectedActor('alice', 'alice')).toBe(true)
    expect(isProtectedActor('codex', 'alice')).toBe(false)
    expect(isProtectedActor('codex', null)).toBe(false)
  })

  it('409 duplicate_key, 409 protected, 403, 422 오류를 명확한 안내 문구로 변환한다', () => {
    const dup = new ApiError(409, 'conflict', '이미 등록된 행위자 ID입니다.', [
      { field: 'id', reason: 'duplicate_key', message: '같은 ID의 행위자가 이미 등록되어 있습니다.' },
    ])
    const prot = new ApiError(409, 'conflict', '보호된 행위자는 비활성화할 수 없습니다.', [
      { field: 'actor', reason: 'protected', message: '호출자 본인과 system 행위자는 비활성화할 수 없습니다.' },
    ])
    const forbidden = new ApiError(403, 'forbidden', '사용자 행위자만 호출할 수 있습니다.', [
      { reason: 'user_only', message: '행위자 토큰으로는 호출할 수 없는 경로입니다.' },
    ])
    const validation = new ApiError(422, 'validation_failed', '요청 값이 규칙에 맞지 않습니다.', [
      { field: 'id', message: '행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다.' },
    ])

    expect(actorMutationErrorMessage(dup)).toContain('이미 등록된 행위자')
    expect(actorMutationErrorMessage(prot)).toContain('호출자 본인과 system')
    expect(actorMutationErrorMessage(forbidden)).toContain('사용자 행위자만')
    expect(actorMutationErrorMessage(validation)).toContain('영문 소문자와 숫자 1~32자')
  })
})
