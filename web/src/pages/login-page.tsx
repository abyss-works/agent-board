import { ChevronDownIcon, ChevronUpIcon, KeyRoundIcon, Link2Icon, Loader2Icon } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import {
  ApiError,
  NetworkError,
  ServerUnavailableError,
  beginPasskeyLogin,
  consumeAuthLink,
  errorMessage,
  finishPasskeyLogin,
} from '@/api/client'
import { useHealth } from '@/api/queries'
import { BASE_URL, CLIENT_HOST, useAppState } from '@/app/state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { cn } from '@/lib/utils'
import { getPasskeyAssertion, isPasskeySupported, parseAuthLinkCode, webauthnErrorMessage } from '@/lib/webauthn'

function formatApiError(err: ApiError): string {
  return err.details[0]?.message || err.message
}

function formatPasskeyError(err: unknown): string {
  if (err instanceof ApiError) {
    return formatApiError(err)
  }
  if (err instanceof NetworkError || err instanceof ServerUnavailableError) {
    return errorMessage(err)
  }
  return webauthnErrorMessage(err)
}

export function LoginPage() {
  const { authSession, authNotice, applyAuthSession } = useAppState()
  const health = useHealth(true)
  const needsSetup = Boolean(authSession?.needs_setup)
  const passkeySupported = isPasskeySupported()
  const [linkOpen, setLinkOpen] = useState(() => !passkeySupported)
  const [linkInput, setLinkInput] = useState('')
  const [passkeyPending, setPasskeyPending] = useState(false)
  const [linkPending, setLinkPending] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const busy = passkeyPending || linkPending
  const host = typeof window !== 'undefined' ? window.location.host : ''
  const notice = error ?? authNotice
  const parsedCode = parseAuthLinkCode(linkInput)

  const handlePasskeyLogin = async () => {
    if (busy) return
    if (!passkeySupported) {
      setLinkOpen(true)
      setError('이 브라우저 환경에서는 패스키를 사용할 수 없습니다. 아래 1회용 로그인 링크를 사용해 주세요.')
      return
    }
    setPasskeyPending(true)
    setError(null)
    try {
      const opts = await beginPasskeyLogin(BASE_URL, CLIENT_HOST)
      const credential = await getPasskeyAssertion(opts.publicKey)
      const session = await finishPasskeyLogin(BASE_URL, CLIENT_HOST, {
        challenge_id: opts.challenge_id,
        credential,
      })
      if (session.authenticated && session.actor) {
        applyAuthSession?.(session)
      } else {
        setError('패스키 로그인을 완료하지 못했습니다. 다시 시도해 주세요.')
      }
    } catch (err) {
      setError(formatPasskeyError(err))
    } finally {
      setPasskeyPending(false)
    }
  }

  const handleLinkSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (busy) return
    const code = parseAuthLinkCode(linkInput)
    if (!code) return
    setLinkPending(true)
    setError(null)
    try {
      const session = await consumeAuthLink(BASE_URL, CLIENT_HOST, code)
      if (session.authenticated && session.actor) {
        applyAuthSession?.(session)
      } else {
        setError('1회용 로그인 링크가 만료되었거나 이미 사용되었습니다.')
      }
    } catch (err) {
      setError(err instanceof ApiError ? formatApiError(err) : errorMessage(err))
    } finally {
      setLinkPending(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center bg-background p-6">
      <div className="w-full max-w-sm">
        <div className="mb-6 flex items-center gap-2.5">
          <div className="flex size-8 items-center justify-center rounded-lg bg-primary text-primary-foreground">
            <span className="text-sm font-bold">ab</span>
          </div>
          <div>
            <h1 className="text-sm font-semibold tracking-tight">agent-board</h1>
            <p className="text-[0.6875rem] text-muted-foreground">
              {needsSetup ? '첫 사용자 개통을 진행합니다' : '워크스페이스에 로그인합니다'}
            </p>
          </div>
        </div>

        <div className="space-y-4 rounded-xl border bg-card p-5 shadow-xl">
          <div className="flex flex-wrap items-center justify-between gap-x-2 gap-y-1 rounded-md border border-input/70 bg-muted/30 px-2.5 py-2 text-[0.75rem]">
            <span className="flex items-center gap-1.5 text-muted-foreground">
              <span
                className={cn(
                  'size-1.5 shrink-0 rounded-full',
                  health.isPending ? 'bg-zinc-500' : health.isError ? 'bg-rose-400' : 'bg-emerald-400',
                )}
              />
              <span>
                {health.isPending
                  ? '서버 상태 확인 중'
                  : health.isError
                    ? '서버에 연결할 수 없습니다. 꺼져 있거나 주소가 다릅니다.'
                    : '서버 연결됨'}
              </span>
            </span>
            {!health.isPending && !health.isError && host ? (
              <span className="truncate font-mono text-[0.6875rem] text-muted-foreground">{host}</span>
            ) : null}
          </div>

          {needsSetup ? (
            <div className="space-y-4">
              <div className="space-y-1">
                <h2 className="text-sm font-semibold tracking-tight">첫 사용자 시작하기</h2>
                <p className="text-xs leading-relaxed text-muted-foreground">
                  서버 시작 안내에 출력된 1회용 개통 링크를 열거나 개통 코드를 입력하면 바로 로그인하고 패스키를 등록할
                  수 있습니다.
                </p>
              </div>

              <form onSubmit={(e) => void handleLinkSubmit(e)} className="space-y-3">
                <div className="space-y-1.5">
                  <Label htmlFor="auth-link">1회용 개통 링크 또는 코드</Label>
                  <div className="relative">
                    <Link2Icon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      id="auth-link"
                      type="text"
                      value={linkInput}
                      onChange={(e) => setLinkInput(e.target.value)}
                      placeholder="개통 링크 또는 1회용 코드를 붙여 넣으세요"
                      autoComplete="off"
                      autoFocus
                      spellCheck={false}
                      className="pl-8 font-mono"
                    />
                  </div>
                </div>

                {notice ? (
                  <p
                    role="alert"
                    className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-[0.75rem] text-destructive"
                  >
                    {notice}
                  </p>
                ) : null}

                <Button type="submit" className="w-full" disabled={!parsedCode || busy}>
                  {linkPending ? (
                    <>
                      <Loader2Icon className="size-3.5 animate-spin" />
                      확인 중
                    </>
                  ) : (
                    '시작하기'
                  )}
                </Button>
              </form>
            </div>
          ) : (
            <div className="space-y-4">
              <div className="space-y-2">
                <Button
                  type="button"
                  className="w-full"
                  disabled={!passkeySupported || busy}
                  onClick={() => void handlePasskeyLogin()}
                >
                  {passkeyPending ? (
                    <>
                      <Loader2Icon className="size-3.5 animate-spin" />
                      패스키 확인 중
                    </>
                  ) : (
                    <>
                      <KeyRoundIcon className="size-3.5" />
                      패스키로 로그인
                    </>
                  )}
                </Button>

                {!passkeySupported ? (
                  <p className="text-[0.75rem] leading-relaxed text-muted-foreground">
                    이 브라우저 환경에서는 패스키를 사용할 수 없습니다. 아래 1회용 로그인 링크를 사용해 주세요.
                  </p>
                ) : null}
              </div>

              {notice ? (
                <p
                  role="alert"
                  className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-[0.75rem] text-destructive"
                >
                  {notice}
                </p>
              ) : null}

              <div className="border-t pt-3">
                <button
                  type="button"
                  aria-expanded={linkOpen}
                  onClick={() => setLinkOpen((open) => !open)}
                  className="flex w-full cursor-pointer items-center justify-between text-left text-xs text-muted-foreground transition-colors hover:text-foreground"
                >
                  <span>1회용 초대·로그인 링크로 들어가기</span>
                  {linkOpen ? <ChevronUpIcon className="size-3.5 shrink-0" /> : <ChevronDownIcon className="size-3.5 shrink-0" />}
                </button>

                {linkOpen ? (
                  <form onSubmit={(e) => void handleLinkSubmit(e)} className="mt-3 space-y-3">
                    <div className="relative">
                      <Link2Icon className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
                      <Input
                        id="auth-link"
                        type="text"
                        value={linkInput}
                        onChange={(e) => setLinkInput(e.target.value)}
                        placeholder="초대 링크 또는 1회용 코드를 붙여 넣으세요"
                        autoComplete="off"
                        spellCheck={false}
                        className="pl-8 font-mono"
                      />
                    </div>

                    <Button type="submit" variant="outline" className="w-full" disabled={!parsedCode || busy}>
                      {linkPending ? (
                        <>
                          <Loader2Icon className="size-3.5 animate-spin" />
                          확인 중
                        </>
                      ) : (
                        '링크로 로그인'
                      )}
                    </Button>

                    <p className="text-[0.6875rem] leading-relaxed text-muted-foreground">
                      관리자가 발급한 1회용 링크를 열거나 터미널에서 agb web으로 바로 접속할 수 있습니다.
                    </p>
                  </form>
                ) : null}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
