import { useQueryClient } from '@tanstack/react-query'
import { AlertCircleIcon, CopyIcon, KeyRoundIcon, Link2Icon, LockIcon, PlusIcon, ShieldCheckIcon, XIcon } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { ApiError, errorMessage, type ApiClient } from '@/api/client'
import {
  PASSKEYS_QUERY_KEY,
  useActors,
  useCreateActor,
  useCreateAuthLink,
  useDeletePasskey,
  usePasskeys,
  usePatchActor,
} from '@/api/queries'
import type { Actor, ActorKind, AuthLinkCreated, PasskeySummary } from '@/api/types'
import { useApi, useAppState } from '@/app/state'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { ActorChip } from '@/components/issue/meta'
import { PageHeader } from '@/components/layout/page-header'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { actorMutationErrorMessage, isProtectedActor, isValidActorId } from '@/lib/actors'
import { formatKst } from '@/lib/time'
import { cn } from '@/lib/utils'
import { createPasskeyCredential, isPasskeySupported, webauthnErrorMessage } from '@/lib/webauthn'

const ACTOR_KIND_OPTIONS: { value: ActorKind; label: string }[] = [
  { value: 'agent', label: '에이전트 (agent)' },
  { value: 'user', label: '사용자 (user)' },
]

export function ActorErrorAlert({ error, className }: { error: unknown; className?: string }) {
  if (!error) return null
  return (
    <div
      role="alert"
      className={cn(
        'flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive',
        className,
      )}
    >
      <AlertCircleIcon className="mt-0.5 size-3.5 shrink-0" />
      <span className="leading-snug">{actorMutationErrorMessage(error)}</span>
    </div>
  )
}

function ActorKindBadge({ kind }: { kind: ActorKind }) {
  return (
    <span className="inline-flex items-center gap-1.5 text-xs">
      <span>{kind === 'user' ? '사용자' : '에이전트'}</span>
      <span className="font-mono text-[0.6875rem] text-muted-foreground">{kind}</span>
    </span>
  )
}

export function IssuedAuthLinkBanner({
  link,
  url,
  onCopy,
  onClose,
}: {
  link: AuthLinkCreated
  url: string
  onCopy: (url: string) => void
  onClose: () => void
}) {
  return (
    <div
      role="region"
      aria-label="발급된 1회용 로그인 링크"
      className="space-y-2.5 rounded-lg border border-sky-500/40 bg-sky-500/10 p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2 text-xs">
          <Link2Icon className="size-3.5 shrink-0 text-sky-400" />
          <span className="font-semibold text-foreground">1회용 로그인 링크가 발급되었습니다</span>
          <ActorChip actor={link.actor} />
          <span className="text-muted-foreground">
            만료:{' '}
            <time dateTime={link.expires_at} className="font-mono whitespace-nowrap tabular-nums">
              {formatKst(link.expires_at)}
            </time>
          </span>
        </div>
        <Button variant="ghost" size="xs" aria-label="발급된 링크 배너 닫기" onClick={onClose}>
          <XIcon className="size-3" />
          닫기
        </Button>
      </div>
      <p className="text-[0.6875rem] text-muted-foreground">
        이 1회용 링크는 한 번 사용하면 즉시 만료됩니다. 본인 새 기기 로그인이나 해당 사용자 초대 용도로만 전달해 주세요.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          readOnly
          value={url}
          aria-label="발급된 1회용 로그인 링크 URL"
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-48 flex-1 bg-background/80 font-mono text-xs"
        />
        <Button variant="secondary" size="sm" aria-label="로그인 링크 복사" onClick={() => onCopy(url)}>
          <CopyIcon className="size-3.5" />
          복사
        </Button>
      </div>
    </div>
  )
}

export function PasskeySection({
  items,
  isPending,
  isError,
  error,
  supported,
  name,
  registering,
  deletingId,
  actionError,
  showUnregisteredBadge = false,
  api,
  createCredential = createPasskeyCredential,
  onNameChange,
  onRegisterStart,
  onRegistered,
  onRegisterError,
  onRegisterFinally,
  onDelete,
  onRetry,
}: {
  items: PasskeySummary[] | undefined
  isPending: boolean
  isError: boolean
  error: unknown
  supported: boolean
  name: string
  registering: boolean
  deletingId: number | null
  actionError: string | null
  showUnregisteredBadge?: boolean
  api: Pick<ApiClient, 'beginPasskeyRegister' | 'finishPasskeyRegister'>
  createCredential?: typeof createPasskeyCredential
  onNameChange: (value: string) => void
  onRegisterStart: () => void
  onRegistered: () => Promise<void> | void
  onRegisterError: (err: unknown) => void
  onRegisterFinally: () => void
  onDelete: (passkey: PasskeySummary) => void
  onRetry: () => void
}) {
  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault()
    if (!supported || registering) return
    const trimmedName = name.trim() || undefined
    onRegisterStart()
    try {
      const begin = await api.beginPasskeyRegister(trimmedName)
      const credential = await createCredential(begin.publicKey)
      await api.finishPasskeyRegister({
        challenge_id: begin.challenge_id,
        ...(trimmedName !== undefined ? { name: trimmedName } : {}),
        credential,
      })
      await onRegistered()
    } catch (err) {
      onRegisterError(err)
    } finally {
      onRegisterFinally()
    }
  }

  return (
    <section aria-label="내 패스키 관리" className="space-y-3 rounded-lg border bg-card/50 p-4">
      <div className="flex flex-wrap items-center gap-2">
        <div>
          <div className="flex items-center gap-2">
            <h3 className="text-xs font-semibold">내 패스키</h3>
            {showUnregisteredBadge ? <Badge variant="warning">미등록</Badge> : null}
          </div>
          <p className="mt-0.5 text-[0.6875rem] text-muted-foreground">
            현재 로그인한 계정에 기기 패스키를 등록하면 다음부터 버튼 한 번으로 로그인할 수 있습니다.
          </p>
        </div>
      </div>

      <form onSubmit={handleSubmit} className="flex flex-wrap items-end gap-3">
        <div className="min-w-48 flex-1 space-y-1.5">
          <Label htmlFor="new-passkey-name">기기 이름</Label>
          <Input
            id="new-passkey-name"
            value={name}
            onChange={(e) => onNameChange(e.target.value)}
            placeholder="기기 이름 (선택, 예: 작업 PC)"
            autoComplete="off"
            disabled={!supported || registering}
            className="text-xs"
          />
        </div>
        <Button type="submit" size="sm" disabled={!supported || registering}>
          <KeyRoundIcon />
          {registering ? '패스키 등록 중' : '이 기기에 패스키 등록'}
        </Button>
      </form>

      {!supported ? (
        <p className="text-[0.6875rem] text-amber-400">
          이 브라우저 환경에서는 패스키 등록을 지원하지 않습니다. HTTPS 또는 localhost에서 시도해 주세요.
        </p>
      ) : null}

      {actionError ? (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
        >
          <AlertCircleIcon className="mt-0.5 size-3.5 shrink-0" />
          <span className="leading-snug">{actionError}</span>
        </div>
      ) : null}

      {isPending ? <Loading /> : null}
      {isError ? <QueryError error={error} onRetry={onRetry} /> : null}
      {items && items.length === 0 ? (
        <p className="rounded-md border border-dashed border-border/70 px-3 py-4 text-center text-xs text-muted-foreground">
          등록된 패스키가 없습니다. 패스키를 등록하면 다음부터 버튼 한 번으로 로그인할 수 있습니다.
        </p>
      ) : null}
      {items && items.length > 0 ? (
        <div className="overflow-hidden rounded-md border border-border/70 bg-background/40">
          <table className="w-full text-[0.8125rem]">
            <thead>
              <tr className="border-b text-left text-[0.6875rem] text-muted-foreground">
                <th className="py-2 pr-3 pl-3 font-medium">이름</th>
                <th className="px-3 py-2 font-medium">등록 시각</th>
                <th className="px-3 py-2 font-medium">최근 사용</th>
                <th className="py-2 pr-3 pl-3 text-right font-medium">작업</th>
              </tr>
            </thead>
            <tbody>
              {items.map((p) => {
                const label = p.name.trim() || `패스키 #${p.id}`
                const deleting = deletingId === p.id
                return (
                  <tr key={p.id} className="border-b border-border/60 transition-colors last:border-b-0 hover:bg-accent/40">
                    <td className="py-2 pr-3 pl-3 font-medium text-foreground">{label}</td>
                    <td className="px-3 py-2 text-xs text-muted-foreground">
                      <time dateTime={p.created_at} className="whitespace-nowrap tabular-nums">
                        {formatKst(p.created_at)}
                      </time>
                    </td>
                    <td className="px-3 py-2 text-xs text-muted-foreground">
                      {p.last_used_at ? (
                        <time dateTime={p.last_used_at} className="whitespace-nowrap tabular-nums">
                          {formatKst(p.last_used_at)}
                        </time>
                      ) : (
                        <span className="text-muted-foreground/70">-</span>
                      )}
                    </td>
                    <td className="py-2 pr-3 pl-3 text-right">
                      <Button
                        variant="destructive"
                        size="xs"
                        disabled={deleting}
                        aria-label={`${label} 패스키 폐기`}
                        onClick={() => onDelete(p)}
                      >
                        폐기
                      </Button>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      ) : null}
    </section>
  )
}

export function ActorTable({
  items,
  currentActor,
  pendingActorId,
  pendingLinkActorId = null,
  onToggle,
  onIssueAuthLink,
}: {
  items: Actor[]
  currentActor: string | null
  pendingActorId: string | null
  pendingLinkActorId?: string | null
  onToggle: (actor: Actor, nextActive: boolean) => void
  onIssueAuthLink?: (actor: Actor) => void
}) {
  if (items.length === 0) return <EmptyState>등록된 행위자가 없습니다.</EmptyState>

  return (
    <table className="w-full text-[0.8125rem]">
      <thead>
        <tr className="border-b text-left text-[0.6875rem] text-muted-foreground">
          <th className="py-2 pr-3 pl-4 font-medium">행위자</th>
          <th className="px-3 py-2 font-medium">종류</th>
          <th className="px-3 py-2 font-medium">상태</th>
          <th className="px-3 py-2 font-medium">최근 변경</th>
          <th className="py-2 pr-4 pl-3 text-right font-medium">작업</th>
        </tr>
      </thead>
      <tbody>
        {items.map((a) => {
          const isSelf = currentActor !== null && a.id === currentActor
          const isSystem = a.id === 'system'
          const protectedActor = isProtectedActor(a.id, currentActor)
          const busy = pendingActorId === a.id
          const canIssueAuthLink = a.kind === 'user' && a.active && a.id !== 'system'
          const issuingLink = pendingLinkActorId === a.id
          return (
            <tr key={a.id} className="border-b border-border/60 transition-colors last:border-b-0 hover:bg-accent/40">
              <td className="py-2.5 pr-3 pl-4">
                <div className="flex flex-wrap items-center gap-1.5">
                  <ActorChip actor={a.id} />
                  {isSelf ? (
                    <Badge variant="info" title="현재 로그인한 본인 행위자는 비활성화할 수 없습니다.">
                      <ShieldCheckIcon className="size-3" />
                      본인 · 보호됨
                    </Badge>
                  ) : null}
                  {isSystem ? (
                    <Badge variant="outline" title="system 행위자는 비활성화할 수 없습니다.">
                      <LockIcon className="size-3" />
                      시스템 · 보호됨
                    </Badge>
                  ) : null}
                </div>
              </td>
              <td className="px-3 py-2.5">
                <ActorKindBadge kind={a.kind} />
              </td>
              <td className="px-3 py-2.5">
                {a.active ? <Badge variant="success">활성</Badge> : <Badge variant="outline">비활성</Badge>}
              </td>
              <td className="px-3 py-2.5 text-xs text-muted-foreground">
                {a.updated_at ? (
                  <span className="inline-flex flex-wrap items-center gap-x-1.5">
                    <time dateTime={a.updated_at} className="whitespace-nowrap tabular-nums">
                      {formatKst(a.updated_at)}
                    </time>
                    {a.updated_by ? <span>· {a.updated_by}</span> : null}
                  </span>
                ) : (
                  <span className="text-muted-foreground/70">-</span>
                )}
              </td>
              <td className="py-2.5 pr-4 pl-3 text-right">
                <div className="inline-flex items-center justify-end gap-1.5">
                  {canIssueAuthLink ? (
                    <Button
                      variant="outline"
                      size="xs"
                      disabled={issuingLink}
                      aria-label={`${a.id} 초대·로그인 링크 발급`}
                      onClick={() => onIssueAuthLink?.(a)}
                    >
                      <Link2Icon className="size-3" />
                      {issuingLink ? '발급 중' : '초대·로그인 링크'}
                    </Button>
                  ) : null}
                  {protectedActor && a.active ? (
                    <Button
                      variant="outline"
                      size="xs"
                      disabled
                      title="호출자 본인과 system 행위자는 비활성화할 수 없습니다."
                    >
                      <LockIcon className="size-3" />
                      보호됨
                    </Button>
                  ) : a.active ? (
                    <Button
                      variant="outline"
                      size="xs"
                      disabled={busy}
                      aria-label={`${a.id} 비활성화`}
                      onClick={() => onToggle(a, false)}
                    >
                      비활성화
                    </Button>
                  ) : (
                    <Button
                      variant="secondary"
                      size="xs"
                      disabled={busy}
                      aria-label={`${a.id} 활성화`}
                      onClick={() => onToggle(a, true)}
                    >
                      활성화
                    </Button>
                  )}
                </div>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

export function ActorsPage() {
  const { actor: currentActor, authSession, refreshAuthSession } = useAppState()
  const api = useApi()
  const queryClient = useQueryClient()
  const [params, setParams] = useSearchParams()
  const includeInactive = params.get('include_inactive') === 'true'

  const passkeysQuery = usePasskeys()
  const deletePasskey = useDeletePasskey()
  const createAuthLink = useCreateAuthLink()
  const actorsQuery = useActors(includeInactive)
  const createActor = useCreateActor()
  const patchActor = usePatchActor()

  const [passkeyName, setPasskeyName] = useState('')
  const [registeringPasskey, setRegisteringPasskey] = useState(false)
  const [deletingPasskeyId, setDeletingPasskeyId] = useState<number | null>(null)
  const [passkeyError, setPasskeyError] = useState<string | null>(null)
  const [pendingLinkActorId, setPendingLinkActorId] = useState<string | null>(null)
  const [issuedLink, setIssuedLink] = useState<{ link: AuthLinkCreated; url: string } | null>(null)

  const [newId, setNewId] = useState('')
  const [newKind, setNewKind] = useState<ActorKind>('agent')
  const [formError, setFormError] = useState<unknown>(null)
  const [actionError, setActionError] = useState<unknown>(null)
  const [pendingActorId, setPendingActorId] = useState<string | null>(null)

  const passkeySupported = isPasskeySupported()
  const isNoAuth = authSession?.auth_mode === 'none' || authSession?.local_mode === true
  const showUnregisteredBadge = Boolean(authSession && !isNoAuth && !authSession.has_passkey)

  const toggleIncludeInactive = () => {
    const next = new URLSearchParams(params)
    if (includeInactive) next.delete('include_inactive')
    else next.set('include_inactive', 'true')
    setParams(next, { replace: true })
  }

  const handlePasskeyRegistered = async () => {
    setPasskeyName('')
    setPasskeyError(null)
    await queryClient.invalidateQueries({ queryKey: PASSKEYS_QUERY_KEY })
    await refreshAuthSession?.()
    toast.success('패스키를 등록했습니다')
  }

  const handlePasskeyRegisterError = (err: unknown) => {
    const message =
      err instanceof ApiError ? (err.details[0]?.message || err.message) : webauthnErrorMessage(err)
    setPasskeyError(message)
    toast.error('패스키를 등록하지 못했습니다', { description: message })
  }

  const handleDeletePasskey = (target: PasskeySummary) => {
    setPasskeyError(null)
    setDeletingPasskeyId(target.id)
    deletePasskey.mutate(target.id, {
      onSuccess: () => {
        void refreshAuthSession?.()
        toast.success('패스키를 폐기했습니다')
      },
      onError: (err) => {
        const message = err instanceof ApiError ? (err.details[0]?.message || err.message) : errorMessage(err)
        setPasskeyError(message)
        toast.error('패스키를 폐기하지 못했습니다', { description: message })
      },
      onSettled: () => {
        setDeletingPasskeyId((cur) => (cur === target.id ? null : cur))
      },
    })
  }

  const handleIssueAuthLink = (target: Actor) => {
    setActionError(null)
    setPendingLinkActorId(target.id)
    createAuthLink.mutate(
      { actor: target.id },
      {
        onSuccess: (created) => {
          const origin = typeof window !== 'undefined' && window.location?.origin ? window.location.origin : ''
          const url = `${origin}${created.path}`
          setIssuedLink({ link: created, url })
          if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
            void Promise.resolve(navigator.clipboard.writeText(url)).catch(() => {})
          }
          toast.success('1회용 로그인 링크를 발급했습니다')
        },
        onError: (err) => {
          setActionError(err)
          toast.error('1회용 로그인 링크를 발급하지 못했습니다', { description: actorMutationErrorMessage(err) })
        },
        onSettled: () => {
          setPendingLinkActorId((cur) => (cur === target.id ? null : cur))
        },
      },
    )
  }

  const handleCopyAuthLink = (url: string) => {
    if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) {
      toast.error('이 환경에서는 클립보드 복사를 지원하지 않습니다. 입력창에서 직접 복사해 주세요.')
      return
    }
    void Promise.resolve(navigator.clipboard.writeText(url))
      .then(() => {
        toast.success('로그인 링크를 클립보드에 복사했습니다')
      })
      .catch(() => {
        toast.error('클립보드에 복사하지 못했습니다. 입력창에서 직접 복사해 주세요.')
      })
  }

  const trimmedId = newId.trim()
  const idInvalidHint = trimmedId !== '' && !isValidActorId(trimmedId)

  const handleCreate = (e: FormEvent) => {
    e.preventDefault()
    if (!trimmedId || createActor.isPending) return
    setFormError(null)
    createActor.mutate(
      { id: trimmedId, kind: newKind },
      {
        onSuccess: (created) => {
          setNewId('')
          setFormError(null)
          toast.success(`${created.id} (${created.kind}) 행위자를 등록했습니다`)
        },
        onError: (err) => {
          setFormError(err)
          toast.error('행위자를 등록하지 못했습니다', { description: actorMutationErrorMessage(err) })
        },
      },
    )
  }

  const handleToggle = (target: Actor, nextActive: boolean) => {
    setActionError(null)
    setPendingActorId(target.id)
    patchActor.mutate(
      { id: target.id, active: nextActive },
      {
        onSuccess: (updated) => {
          setActionError(null)
          toast.success(`${updated.id} 행위자를 ${updated.active ? '활성화' : '비활성화'}했습니다`)
        },
        onError: (err) => {
          setActionError(err)
          toast.error('행위자 상태를 바꾸지 못했습니다', { description: actorMutationErrorMessage(err) })
        },
        onSettled: () => {
          setPendingActorId((cur) => (cur === target.id ? null : cur))
        },
      },
    )
  }

  return (
    <>
      <PageHeader title="행위자" meta="에이전트·사용자 액터 레지스트리 관리">
        <Button
          variant={includeInactive ? 'secondary' : 'outline'}
          size="xs"
          aria-pressed={includeInactive}
          onClick={toggleIncludeInactive}
        >
          비활성 포함
        </Button>
      </PageHeader>

      <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-4">
        <PasskeySection
          items={passkeysQuery.data?.items}
          isPending={passkeysQuery.isPending}
          isError={passkeysQuery.isError}
          error={passkeysQuery.error}
          supported={passkeySupported}
          name={passkeyName}
          registering={registeringPasskey}
          deletingId={deletingPasskeyId}
          actionError={passkeyError}
          showUnregisteredBadge={showUnregisteredBadge}
          api={api}
          onNameChange={(value) => {
            setPasskeyName(value)
            if (passkeyError) setPasskeyError(null)
          }}
          onRegisterStart={() => {
            setPasskeyError(null)
            setRegisteringPasskey(true)
          }}
          onRegistered={handlePasskeyRegistered}
          onRegisterError={handlePasskeyRegisterError}
          onRegisterFinally={() => setRegisteringPasskey(false)}
          onDelete={handleDeletePasskey}
          onRetry={() => void passkeysQuery.refetch()}
        />

        {issuedLink ? (
          <IssuedAuthLinkBanner
            link={issuedLink.link}
            url={issuedLink.url}
            onCopy={handleCopyAuthLink}
            onClose={() => setIssuedLink(null)}
          />
        ) : null}

        <section aria-label="새 행위자 등록" className="rounded-lg border bg-card/50 p-4">
          <div className="mb-3">
            <h3 className="text-xs font-semibold">행위자 등록</h3>
            <p className="mt-0.5 text-[0.6875rem] text-muted-foreground">
              새 에이전트는 첫 요청 시 자동 등록되며, 여기서 미리 등록하거나 비활성화할 수 있습니다. ID는 영문 소문자와 숫자 1~32자입니다.
            </p>
          </div>
          <form onSubmit={handleCreate} className="flex flex-wrap items-end gap-3">
            <div className="min-w-48 flex-1 space-y-1.5">
              <Label htmlFor="new-actor-id">행위자 ID</Label>
              <Input
                id="new-actor-id"
                value={newId}
                onChange={(e) => {
                  setNewId(e.target.value)
                  if (formError) setFormError(null)
                }}
                placeholder="예: claude, codex, alice"
                autoComplete="off"
                spellCheck={false}
                aria-invalid={idInvalidHint || undefined}
                className="font-mono text-xs"
              />
            </div>
            <div className="space-y-1.5">
              <Label>종류</Label>
              <div className="flex gap-0.5 rounded-md bg-muted p-0.5" role="group" aria-label="행위자 종류">
                {ACTOR_KIND_OPTIONS.map((opt) => (
                  <button
                    key={opt.value}
                    type="button"
                    aria-pressed={newKind === opt.value}
                    onClick={() => setNewKind(opt.value)}
                    className={cn(
                      'cursor-pointer rounded px-2.5 py-1 text-xs transition-colors',
                      newKind === opt.value
                        ? 'bg-background font-medium text-foreground shadow-sm'
                        : 'text-muted-foreground hover:text-foreground',
                    )}
                  >
                    {opt.label}
                  </button>
                ))}
              </div>
            </div>
            <Button type="submit" size="sm" disabled={!trimmedId || createActor.isPending}>
              <PlusIcon />
              {createActor.isPending ? '등록 중' : '행위자 등록'}
            </Button>
          </form>
          {idInvalidHint ? (
            <p className="mt-2 text-[0.6875rem] text-amber-400">행위자 ID는 영문 소문자와 숫자 1~32자여야 합니다.</p>
          ) : null}
          <ActorErrorAlert error={formError} className="mt-3" />
        </section>

        <section aria-label="등록된 행위자 목록" className="overflow-hidden rounded-lg border bg-card/30">
          <ActorErrorAlert error={actionError} className="m-3" />
          {actorsQuery.isPending ? <Loading /> : null}
          {actorsQuery.isError ? (
            <QueryError error={actorsQuery.error} onRetry={() => void actorsQuery.refetch()} className="m-3" />
          ) : null}
          {actorsQuery.data ? (
            <ActorTable
              items={actorsQuery.data.items}
              currentActor={currentActor}
              pendingActorId={pendingActorId}
              pendingLinkActorId={pendingLinkActorId}
              onToggle={handleToggle}
              onIssueAuthLink={handleIssueAuthLink}
            />
          ) : null}
        </section>
      </div>
    </>
  )
}
