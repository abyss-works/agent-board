import { AlertCircleIcon, LockIcon, PlusIcon, ShieldCheckIcon } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { useActors, useCreateActor, usePatchActor } from '@/api/queries'
import type { Actor, ActorKind } from '@/api/types'
import { useAppState } from '@/app/state'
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

export function ActorTable({
  items,
  currentActor,
  pendingActorId,
  onToggle,
}: {
  items: Actor[]
  currentActor: string | null
  pendingActorId: string | null
  onToggle: (actor: Actor, nextActive: boolean) => void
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
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}

export function ActorsPage() {
  const { actor: currentActor } = useAppState()
  const [params, setParams] = useSearchParams()
  const includeInactive = params.get('include_inactive') === 'true'

  const actorsQuery = useActors(includeInactive)
  const createActor = useCreateActor()
  const patchActor = usePatchActor()

  const [newId, setNewId] = useState('')
  const [newKind, setNewKind] = useState<ActorKind>('agent')
  const [formError, setFormError] = useState<unknown>(null)
  const [actionError, setActionError] = useState<unknown>(null)
  const [pendingActorId, setPendingActorId] = useState<string | null>(null)

  const toggleIncludeInactive = () => {
    const next = new URLSearchParams(params)
    if (includeInactive) next.delete('include_inactive')
    else next.set('include_inactive', 'true')
    setParams(next, { replace: true })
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
        <section aria-label="새 행위자 등록" className="rounded-lg border bg-card/50 p-4">
          <div className="mb-3">
            <h3 className="text-xs font-semibold">행위자 등록</h3>
            <p className="mt-0.5 text-[0.6875rem] text-muted-foreground">
              새 에이전트는 여기에서 먼저 등록한 뒤 기기 승인을 진행해야 합니다. ID는 영문 소문자와 숫자 1~32자입니다.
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
              onToggle={handleToggle}
            />
          ) : null}
        </section>
      </div>
    </>
  )
}
