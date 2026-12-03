import { errorMessage, isActorProtected, isApiError, isDuplicateKey, isForbidden, isValidationFailed } from '@/api/client'
import type { Actor } from '@/api/types'

/** 행위자를 저장하기 전에 로그인한 브라우저가 쓰던 값. 목록에 있으면 기본으로 쓴다. */
export const LEGACY_ACTOR = 'owner'

/** 서버에 kind가 user인 행위자가 하나도 없을 때 보여 주는 안내. */
export const NO_USER_ACTOR_MESSAGE =
  '서버에 사용자 행위자가 없습니다. 서버의 AGB_ACTORS에 kind가 user인 행위자를 선언한 뒤 다시 시도해 주세요.'

const ACTOR_ID_RE = /^[a-z0-9]{1,32}$/

export type ActorResolution =
  | { kind: 'use'; actor: string }
  | { kind: 'choose'; users: string[] }
  | { kind: 'none' }

export function userActorIds(items: Actor[]): string[] {
  return items.filter((a) => a.kind === 'user' && a.active !== false).map((a) => a.id)
}

/** 사용자 행위자가 둘 이상이어야 화면에서 바꿀 곳이 있다. */
export function canSwitchActor(users: string[]): boolean {
  return users.length >= 2
}

/** 행위자 ID 규칙(영문 소문자·숫자 1~32자)을 검사한다. */
export function isValidActorId(id: string): boolean {
  return ACTOR_ID_RE.test(id)
}

/** 호출자 본인과 system 행위자는 비활성화로부터 보호된다. */
export function isProtectedActor(actorId: string, currentActor: string | null): boolean {
  return actorId === 'system' || (currentActor !== null && actorId === currentActor)
}

/** 액터 등록·상태 변경 오류를 사용자에게 보여 줄 명확한 문구로 정리한다. */
export function actorMutationErrorMessage(err: unknown): string {
  if (isDuplicateKey(err)) {
    const detail = isApiError(err) ? err.detailFor('id') : null
    return detail ? `이미 등록된 행위자 ID입니다. (${detail})` : '이미 등록된 행위자 ID입니다.'
  }
  if (isActorProtected(err)) {
    const detail = isApiError(err) ? (err.detailFor('actor') ?? err.details[0]?.message ?? null) : null
    return detail ?? '호출자 본인과 system 행위자는 비활성화할 수 없습니다.'
  }
  if (isValidationFailed(err) && isApiError(err)) {
    const detailText = err.details
      .map((d) => d.message ?? d.reason)
      .filter((m): m is string => Boolean(m))
      .join(' ')
    return detailText || err.message
  }
  if (isForbidden(err) && isApiError(err)) {
    const detailText = err.details
      .map((d) => d.message)
      .filter((m): m is string => Boolean(m))
      .join(' ')
    return detailText ? `${err.message} (${detailText})` : err.message
  }
  return errorMessage(err)
}

/**
 * 서버에 선언된 사용자 행위자 가운데 쓸 것을 정한다. 하나뿐이면 그것을 쓰고, 여럿이면 `preferred`를
 * 앞에서부터 보아 목록에 있는 첫 값을 쓰며 하나도 없으면 고르게 한다. 사용자 행위자가 없으면 none이다.
 */
export function resolveActor(users: string[], preferred: (string | null)[]): ActorResolution {
  if (users.length === 0) return { kind: 'none' }
  if (users.length === 1) return { kind: 'use', actor: users[0] }
  const found = preferred.find((p) => p !== null && users.includes(p))
  if (found) return { kind: 'use', actor: found }
  return { kind: 'choose', users }
}
