import { afterEach, describe, expect, it, vi } from 'vitest'
import type { PasskeyLoginOptions, PasskeyRegisterOptions } from '@/api/types'
import {
  base64UrlToBuffer,
  bufferToBase64Url,
  createPasskeyCredential,
  getPasskeyAssertion,
  isPasskeySupported,
  parseAuthLinkCode,
  webauthnErrorMessage,
} from './webauthn'

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('base64url 변환', () => {
  it('빈 입력과 빈 버퍼를 안전하게 왕복한다', () => {
    const empty = base64UrlToBuffer('')
    expect(empty.byteLength).toBe(0)
    expect(base64UrlToBuffer('   ').byteLength).toBe(0)
    expect(bufferToBase64Url(new ArrayBuffer(0))).toBe('')
    expect(bufferToBase64Url(new Uint8Array(0))).toBe('')
  })

  it('패딩 없는 RFC 4648 base64url로 인코딩·디코딩한다', () => {
    const raw = new Uint8Array([0xfb, 0xff, 0xfe, 0x01, 0x02])
    const encoded = bufferToBase64Url(raw)
    expect(encoded).toBe('-__-AQI')
    expect(encoded).not.toContain('+')
    expect(encoded).not.toContain('/')
    expect(encoded).not.toContain('=')

    const decoded = new Uint8Array(base64UrlToBuffer(encoded))
    expect(Array.from(decoded)).toEqual([0xfb, 0xff, 0xfe, 0x01, 0x02])
  })

  it('표준 base64 패딩과 Uint8Array 부분 슬라이스를 안전하게 처리한다', () => {
    expect(Array.from(new Uint8Array(base64UrlToBuffer('YQ==')))).toEqual([0x61])
    expect(Array.from(new Uint8Array(base64UrlToBuffer('YWE=')))).toEqual([0x61, 0x61])
    expect(Array.from(new Uint8Array(base64UrlToBuffer('+/8=')))).toEqual([0xfb, 0xff])

    const backing = new Uint8Array([0x00, 0x61, 0x62, 0x63, 0xff])
    const slice = backing.subarray(1, 4)
    expect(bufferToBase64Url(slice)).toBe('YWJj')
  })
})

describe('isPasskeySupported', () => {
  it('window.PublicKeyCredential과 navigator.credentials가 모두 있을 때만 참이다', () => {
    expect(isPasskeySupported()).toBe(false)

    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { create: vi.fn(), get: vi.fn() } })
    expect(isPasskeySupported()).toBe(true)

    vi.stubGlobal('window', {})
    expect(isPasskeySupported()).toBe(false)

    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', {})
    expect(isPasskeySupported()).toBe(false)
  })
})

describe('parseAuthLinkCode', () => {
  it('URL과 쿼리 형태에서는 login 파라미터를 추출하고 원문 코드는 공백만 제거한다', () => {
    expect(parseAuthLinkCode('  agbl_sample123  ')).toBe('agbl_sample123')
    expect(parseAuthLinkCode('https://board.example.com/?login=agbl_https1')).toBe('agbl_https1')
    expect(parseAuthLinkCode('http://127.0.0.1:8420/overview?foo=1&login=agbl_http2#top')).toBe('agbl_http2')
    expect(parseAuthLinkCode('/?login=agbl_rel1')).toBe('agbl_rel1')
    expect(parseAuthLinkCode('?login=agbl_query1&x=2')).toBe('agbl_query1')
    expect(parseAuthLinkCode('   ')).toBe('')
  })

  it('login 쿼리가 없는 URL은 원문 문자열을 그대로 돌려준다', () => {
    expect(parseAuthLinkCode('https://board.example.com/overview')).toBe('https://board.example.com/overview')
  })
})

describe('createPasskeyCredential', () => {
  const registerOptions: PasskeyRegisterOptions = {
    challenge: 'Y2hhbGxlbmdl',
    rp: { id: 'example.com', name: 'agent-board' },
    user: { id: 'dXNlci0x', name: 'owner', displayName: 'owner' },
    pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
    timeout: 60_000,
    attestation: 'none',
    authenticatorSelection: { residentKey: 'required', userVerification: 'preferred' },
    excludeCredentials: [{ type: 'public-key', id: 'ZXhjbHVkZQ', transports: ['internal'] }],
  }

  it('옵션 바이너리 필드를 ArrayBuffer로 변환해 create를 호출하고 응답을 base64url로 직렬화한다', async () => {
    const create = vi.fn(async () => ({
      id: 'cred-id-1',
      rawId: new Uint8Array([1, 2, 3]).buffer,
      type: 'public-key',
      response: {
        clientDataJSON: new Uint8Array([10, 11]).buffer,
        attestationObject: new Uint8Array([20, 21, 22]).buffer,
        getTransports: () => ['internal', 'hybrid'],
      },
    }))
    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { create } })

    const payload = await createPasskeyCredential(registerOptions)

    expect(create).toHaveBeenCalledTimes(1)
    const arg = (create.mock.calls[0] as unknown as [CredentialCreationOptions])[0]
    expect(arg.publicKey?.challenge).toBeInstanceOf(ArrayBuffer)
    expect(bufferToBase64Url(arg.publicKey!.challenge as ArrayBuffer)).toBe('Y2hhbGxlbmdl')
    expect(arg.publicKey?.user.id).toBeInstanceOf(ArrayBuffer)
    expect(bufferToBase64Url(arg.publicKey!.user.id as ArrayBuffer)).toBe('dXNlci0x')
    expect(arg.publicKey?.excludeCredentials?.[0].id).toBeInstanceOf(ArrayBuffer)
    expect(bufferToBase64Url(arg.publicKey!.excludeCredentials![0].id as ArrayBuffer)).toBe('ZXhjbHVkZQ')

    expect(payload).toEqual({
      id: 'cred-id-1',
      rawId: bufferToBase64Url(new Uint8Array([1, 2, 3])),
      type: 'public-key',
      transports: ['internal', 'hybrid'],
      response: {
        clientDataJSON: bufferToBase64Url(new Uint8Array([10, 11])),
        attestationObject: bufferToBase64Url(new Uint8Array([20, 21, 22])),
      },
    })
  })

  it('getTransports가 없으면 빈 배열로 직렬화한다', async () => {
    const create = vi.fn(async () => ({
      id: 'cred-id-2',
      rawId: new Uint8Array([4, 5]).buffer,
      type: 'public-key',
      response: {
        clientDataJSON: new Uint8Array([6]).buffer,
        attestationObject: new Uint8Array([7]).buffer,
      },
    }))
    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { create } })

    const payload = await createPasskeyCredential(registerOptions)
    expect(payload.transports).toEqual([])
  })

  it('패스키 미지원 환경이거나 create가 null을 돌려주면 오류를 던진다', async () => {
    await expect(createPasskeyCredential(registerOptions)).rejects.toThrow()

    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { create: vi.fn(async () => null) } })
    await expect(createPasskeyCredential(registerOptions)).rejects.toThrow()
  })
})

describe('getPasskeyAssertion', () => {
  const loginOptions: PasskeyLoginOptions = {
    challenge: 'bG9naW4tY2hhbGxlbmdl',
    rpId: 'example.com',
    timeout: 60_000,
    userVerification: 'preferred',
    allowCredentials: [{ type: 'public-key', id: 'YWxsb3dlZA', transports: ['usb'] }],
  }

  it('옵션을 ArrayBuffer로 변환해 get을 호출하고 userHandle이 있을 때만 포함한다', async () => {
    const get = vi.fn(async () => ({
      id: 'cred-assert-1',
      rawId: new Uint8Array([9, 8]).buffer,
      type: 'public-key',
      response: {
        clientDataJSON: new Uint8Array([1, 1]).buffer,
        authenticatorData: new Uint8Array([2, 2]).buffer,
        signature: new Uint8Array([3, 3]).buffer,
        userHandle: new Uint8Array([4, 4]).buffer,
      },
    }))
    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { get } })

    const payload = await getPasskeyAssertion(loginOptions)

    expect(get).toHaveBeenCalledTimes(1)
    const arg = (get.mock.calls[0] as unknown as [CredentialRequestOptions])[0]
    expect(bufferToBase64Url(arg.publicKey!.challenge as ArrayBuffer)).toBe('bG9naW4tY2hhbGxlbmdl')
    expect(bufferToBase64Url(arg.publicKey!.allowCredentials![0].id as ArrayBuffer)).toBe('YWxsb3dlZA')

    expect(payload).toEqual({
      id: 'cred-assert-1',
      rawId: bufferToBase64Url(new Uint8Array([9, 8])),
      type: 'public-key',
      response: {
        clientDataJSON: bufferToBase64Url(new Uint8Array([1, 1])),
        authenticatorData: bufferToBase64Url(new Uint8Array([2, 2])),
        signature: bufferToBase64Url(new Uint8Array([3, 3])),
        userHandle: bufferToBase64Url(new Uint8Array([4, 4])),
      },
    })
  })

  it('userHandle이 null이거나 비어 있으면 응답 객체에서 생략한다', async () => {
    const get = vi.fn(async () => ({
      id: 'cred-assert-2',
      rawId: new Uint8Array([9]).buffer,
      type: 'public-key',
      response: {
        clientDataJSON: new Uint8Array([1]).buffer,
        authenticatorData: new Uint8Array([2]).buffer,
        signature: new Uint8Array([3]).buffer,
        userHandle: null,
      },
    }))
    vi.stubGlobal('window', { PublicKeyCredential: class {} })
    vi.stubGlobal('navigator', { credentials: { get } })

    const payload = await getPasskeyAssertion({ challenge: 'bG9naW4' })
    expect(payload.response).not.toHaveProperty('userHandle')
  })
})

describe('webauthnErrorMessage', () => {
  it('주요 WebAuthn DOMException 이름을 한국어 안내로 변환한다', () => {
    expect(webauthnErrorMessage(new DOMException('cancelled', 'NotAllowedError'))).toBe(
      '패스키 인증이 취소되었거나 등록된 패스키가 없습니다.',
    )
    expect(webauthnErrorMessage(new DOMException('exists', 'InvalidStateError'))).toBe(
      '이 기기의 패스키가 이미 등록되어 있습니다.',
    )
    expect(webauthnErrorMessage(new DOMException('insecure', 'SecurityError'))).toBe(
      '패스키는 HTTPS 또는 localhost 주소에서만 사용할 수 있습니다.',
    )
    expect(webauthnErrorMessage(new Error('사용자 정의 오류'))).toBe('사용자 정의 오류')
    expect(webauthnErrorMessage(null)).toBe('패스키 요청을 처리하지 못했습니다.')
  })
})
