import type {
  PasskeyLoginCredentialPayload,
  PasskeyLoginOptions,
  PasskeyRegisterCredentialPayload,
  PasskeyRegisterOptions,
} from '@/api/types'

/** RFC 4648 base64url(패딩 없음) 및 표준 base64 문자열을 ArrayBuffer로 디코딩한다. */
export function base64UrlToBuffer(value: string): ArrayBuffer {
  const trimmed = value.trim()
  if (!trimmed) return new ArrayBuffer(0)
  const base64 = trimmed.replace(/-/g, '+').replace(/_/g, '/')
  const padLength = (4 - (base64.length % 4)) % 4
  const padded = base64 + '='.repeat(padLength)
  const binary = atob(padded)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) {
    bytes[i] = binary.charCodeAt(i)
  }
  return bytes.buffer
}

/** ArrayBuffer 또는 Uint8Array를 패딩 없는 RFC 4648 base64url 문자열로 인코딩한다. */
export function bufferToBase64Url(buf: ArrayBuffer | Uint8Array): string {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf)
  if (bytes.byteLength === 0) return ''
  let binary = ''
  for (let i = 0; i < bytes.byteLength; i++) {
    binary += String.fromCharCode(bytes[i])
  }
  return btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/g, '')
}

/** 현재 브라우저 환경이 WebAuthn 패스키 API를 지원하는지 확인한다. */
export function isPasskeySupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    typeof navigator.credentials !== 'undefined' &&
    navigator.credentials !== null
  )
}

/**
 * 1회용 로그인 링크 URL(`https://.../?login=...`, `/?login=...`, `?login=...`)에서
 * `login` 쿼리 값을 추출한다. 일반 코드 문자열이면 앞뒤 공백만 정리해 반환한다.
 */
export function parseAuthLinkCode(input: string): string {
  const trimmed = input.trim()
  if (!trimmed) return ''
  if (/^https?:\/\//i.test(trimmed)) {
    try {
      const code = new URL(trimmed).searchParams.get('login')
      if (code !== null) return code.trim()
    } catch {
      return trimmed
    }
    return trimmed
  }
  if (trimmed.startsWith('?')) {
    const code = new URLSearchParams(trimmed.slice(1)).get('login')
    if (code !== null) return code.trim()
    return trimmed
  }
  if (trimmed.startsWith('/')) {
    try {
      const code = new URL(trimmed, 'http://localhost').searchParams.get('login')
      if (code !== null) return code.trim()
    } catch {
      return trimmed
    }
  }
  return trimmed
}

/** 서버가 내려준 패스키 등록 옵션으로 브라우저 인증기를 호출하고 전송용 페이로드로 직렬화한다. */
export async function createPasskeyCredential(
  publicKey: PasskeyRegisterOptions,
): Promise<PasskeyRegisterCredentialPayload> {
  if (!isPasskeySupported()) {
    throw new Error('이 브라우저는 패스키를 지원하지 않습니다.')
  }

  const creationOptions: PublicKeyCredentialCreationOptions = {
    challenge: base64UrlToBuffer(publicKey.challenge),
    rp: publicKey.rp,
    user: {
      id: base64UrlToBuffer(publicKey.user.id),
      name: publicKey.user.name,
      displayName: publicKey.user.displayName,
    },
    pubKeyCredParams: publicKey.pubKeyCredParams,
    ...(publicKey.timeout !== undefined ? { timeout: publicKey.timeout } : {}),
    ...(publicKey.attestation !== undefined ? { attestation: publicKey.attestation } : {}),
    ...(publicKey.authenticatorSelection !== undefined
      ? { authenticatorSelection: publicKey.authenticatorSelection }
      : {}),
    ...(publicKey.excludeCredentials
      ? {
          excludeCredentials: publicKey.excludeCredentials.map((cred) => ({
            type: cred.type,
            id: base64UrlToBuffer(cred.id),
            ...(cred.transports ? { transports: cred.transports as AuthenticatorTransport[] } : {}),
          })),
        }
      : {}),
  }

  const credential = await navigator.credentials.create({ publicKey: creationOptions })
  if (!credential || credential.type !== 'public-key' || !('rawId' in credential) || !('response' in credential)) {
    throw new Error('패스키 생성 응답을 받지 못했습니다.')
  }

  const pk = credential as PublicKeyCredential
  const response = pk.response as AuthenticatorAttestationResponse
  const rawId = bufferToBase64Url(pk.rawId)
  const transports = typeof response.getTransports === 'function' ? response.getTransports() : []

  return {
    id: pk.id || rawId,
    rawId,
    type: pk.type,
    transports,
    response: {
      clientDataJSON: bufferToBase64Url(response.clientDataJSON),
      attestationObject: bufferToBase64Url(response.attestationObject),
    },
  }
}

/** 서버가 내려준 패스키 로그인 옵션으로 브라우저 인증기를 호출하고 전송용 페이로드로 직렬화한다. */
export async function getPasskeyAssertion(
  publicKey: PasskeyLoginOptions,
): Promise<PasskeyLoginCredentialPayload> {
  if (!isPasskeySupported()) {
    throw new Error('이 브라우저는 패스키를 지원하지 않습니다.')
  }

  const requestOptions: PublicKeyCredentialRequestOptions = {
    challenge: base64UrlToBuffer(publicKey.challenge),
    ...(publicKey.rpId !== undefined ? { rpId: publicKey.rpId } : {}),
    ...(publicKey.timeout !== undefined ? { timeout: publicKey.timeout } : {}),
    ...(publicKey.userVerification !== undefined ? { userVerification: publicKey.userVerification } : {}),
    ...(publicKey.allowCredentials
      ? {
          allowCredentials: publicKey.allowCredentials.map((cred) => ({
            type: cred.type,
            id: base64UrlToBuffer(cred.id),
            ...(cred.transports ? { transports: cred.transports as AuthenticatorTransport[] } : {}),
          })),
        }
      : {}),
  }

  const credential = await navigator.credentials.get({ publicKey: requestOptions })
  if (!credential || credential.type !== 'public-key' || !('rawId' in credential) || !('response' in credential)) {
    throw new Error('패스키 인증 응답을 받지 못했습니다.')
  }

  const pk = credential as PublicKeyCredential
  const response = pk.response as AuthenticatorAssertionResponse
  const rawId = bufferToBase64Url(pk.rawId)
  const userHandle =
    response.userHandle && response.userHandle.byteLength > 0 ? bufferToBase64Url(response.userHandle) : undefined

  return {
    id: pk.id || rawId,
    rawId,
    type: pk.type,
    response: {
      clientDataJSON: bufferToBase64Url(response.clientDataJSON),
      authenticatorData: bufferToBase64Url(response.authenticatorData),
      signature: bufferToBase64Url(response.signature),
      ...(userHandle !== undefined ? { userHandle } : {}),
    },
  }
}

/** WebAuthn 예외를 사용자에게 보여 줄 한국어 안내 문구로 바꾼다. */
export function webauthnErrorMessage(err: unknown): string {
  const name =
    err instanceof DOMException || err instanceof Error
      ? err.name
      : typeof err === 'object' && err !== null && typeof (err as { name?: unknown }).name === 'string'
        ? (err as { name: string }).name
        : ''

  switch (name) {
    case 'NotAllowedError':
      return '패스키 인증이 취소되었거나 등록된 패스키가 없습니다.'
    case 'InvalidStateError':
      return '이 기기의 패스키가 이미 등록되어 있습니다.'
    case 'SecurityError':
      return '패스키는 HTTPS 또는 localhost 주소에서만 사용할 수 있습니다.'
    case 'NotSupportedError':
      return '이 브라우저나 기기에서는 선택한 패스키 방식을 지원하지 않습니다.'
    case 'AbortError':
      return '패스키 요청이 중단되었습니다.'
    case 'UnknownError':
      return '패스키 인증 중 알 수 없는 오류가 발생했습니다.'
    default:
      break
  }

  if (err instanceof Error && err.message) return err.message
  if (typeof err === 'object' && err !== null && typeof (err as { message?: unknown }).message === 'string') {
    const msg = (err as { message: string }).message
    if (msg) return msg
  }
  return '패스키 요청을 처리하지 못했습니다.'
}
