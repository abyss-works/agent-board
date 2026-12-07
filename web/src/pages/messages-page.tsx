import { CheckCheckIcon, MessageSquareIcon, XIcon } from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { toast } from 'sonner'
import type { MessageListParams } from '@/api/client'
import { useAckMessage, useMessage, useMessages } from '@/api/queries'
import type { Message, MessageState } from '@/api/types'
import { useAppState } from '@/app/state'
import { EmptyState, Loading, QueryError } from '@/components/feedback'
import { IssueLink } from '@/components/issue/issue-link'
import { ActorChip, IssueKey } from '@/components/issue/meta'
import { PageHeader } from '@/components/layout/page-header'
import { Markdown } from '@/components/markdown'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { formatKstDate, formatKstTime } from '@/lib/time'
import { toastError } from '@/lib/toast'
import { cn } from '@/lib/utils'

const MESSAGE_LIST_LIMIT = 200

const STATE_META: Record<MessageState, { label: string; variant: 'success' | 'warning' | 'destructive' }> = {
  active: { label: '활성', variant: 'success' },
  expired: { label: '만료', variant: 'warning' },
  deleted: { label: '삭제', variant: 'destructive' },
}

function MessageStateBadge({ state }: { state: MessageState }) {
  const meta = STATE_META[state] ?? { label: state, variant: 'outline' as const }
  return <Badge variant={meta.variant}>{meta.label}</Badge>
}

function formatKstDateTime(iso: string): string {
  return `${formatKstDate(iso)} ${formatKstTime(iso)}`
}

function formatTargets(message: Pick<Message, 'to' | 'to_role' | 'to_session'>): string[] {
  const targets: string[] = []
  if (message.to) targets.push(`@${message.to}`)
  if (message.to_role) targets.push(`역할:${message.to_role}`)
  if (message.to_session) targets.push(`${message.to_session.actor}/${message.to_session.session_id}`)
  return targets
}

function DetailField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[5.5rem_1fr] gap-2 py-1 text-xs">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words text-foreground/90">{children}</dd>
    </div>
  )
}

export interface MessageFilterBarProps {
  to: string
  unreadOnly: boolean
  includeAll: boolean
  onToChange: (value: string) => void
  onToggleUnread: () => void
  onToggleAll: () => void
}

export function MessageFilterBar({
  to,
  unreadOnly,
  includeAll,
  onToChange,
  onToggleUnread,
  onToggleAll,
}: MessageFilterBarProps) {
  return (
    <div className="flex flex-wrap items-center gap-2 border-b px-4 py-2.5">
      <Input
        type="text"
        value={to}
        onChange={(e) => onToChange(e.target.value)}
        placeholder="수신자 필터 (to)"
        aria-label="수신자 필터"
        className="h-7 w-48 text-xs"
      />
      <Button
        type="button"
        variant={unreadOnly ? 'secondary' : 'outline'}
        size="xs"
        aria-label="미확인만 보기"
        aria-pressed={unreadOnly}
        onClick={onToggleUnread}
      >
        미확인만 보기
      </Button>
      <Button
        type="button"
        variant={includeAll ? 'secondary' : 'outline'}
        size="xs"
        aria-label="만료·삭제 포함"
        aria-pressed={includeAll}
        onClick={onToggleAll}
      >
        만료·삭제 포함
      </Button>
    </div>
  )
}

export interface MessageDetailPanelProps {
  message: Message | undefined
  isPending: boolean
  error: unknown
  ackPending: boolean
  canAck: boolean
  onAck: (id: number) => void
  onClose: () => void
  onRetry?: () => void
}

export function MessageDetailPanel({
  message,
  isPending,
  error,
  ackPending,
  canAck,
  onAck,
  onClose,
  onRetry,
}: MessageDetailPanelProps) {
  if (isPending) {
    return (
      <aside className="flex h-full flex-col border-l bg-card/30">
        <div className="flex h-11 items-center justify-between border-b px-4">
          <span className="text-xs font-medium text-muted-foreground">메시지 상세</span>
          <Button type="button" variant="ghost" size="icon-sm" aria-label="상세 닫기" onClick={onClose}>
            <XIcon className="size-3.5" />
          </Button>
        </div>
        <Loading />
      </aside>
    )
  }

  if (error) {
    return (
      <aside className="flex h-full flex-col border-l bg-card/30">
        <div className="flex h-11 items-center justify-between border-b px-4">
          <span className="text-xs font-medium text-muted-foreground">메시지 상세</span>
          <Button type="button" variant="ghost" size="icon-sm" aria-label="상세 닫기" onClick={onClose}>
            <XIcon className="size-3.5" />
          </Button>
        </div>
        <QueryError error={error} onRetry={onRetry} />
      </aside>
    )
  }

  if (!message) {
    return null
  }

  const targets = formatTargets(message)
  const reads = message.reads ?? []
  const replies = message.replies ?? []

  return (
    <aside className="flex h-full flex-col overflow-hidden border-l bg-card/30">
      <div className="flex items-start justify-between gap-2 border-b px-4 py-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-1.5">
            <MessageStateBadge state={message.state} />
            <span className="font-mono text-[0.6875rem] text-muted-foreground">#{message.id}</span>
            <span className="text-[0.6875rem] text-muted-foreground">{message.age}</span>
          </div>
          <h3 className="mt-1 text-sm font-semibold leading-snug text-foreground break-words">{message.title}</h3>
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {message.state === 'active' ? (
            <Button
              type="button"
              variant="secondary"
              size="xs"
              aria-label="메시지 확인 표시"
              disabled={ackPending || !canAck}
              onClick={() => onAck(message.id)}
            >
              <CheckCheckIcon className="size-3.5" />
              확인 표시
            </Button>
          ) : null}
          <Button type="button" variant="ghost" size="icon-sm" aria-label="상세 닫기" onClick={onClose}>
            <XIcon className="size-3.5" />
          </Button>
        </div>
      </div>

      <div className="flex-1 space-y-5 overflow-y-auto p-4">
        <section>
          <h4 className="mb-1.5 text-[0.6875rem] font-medium text-muted-foreground">본문</h4>
          {message.body ? (
            <div className="rounded-md border border-border/70 bg-background/50 p-3 text-xs">
              <Markdown source={message.body} />
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">본문이 없습니다.</p>
          )}
        </section>

        <section>
          <h4 className="mb-1 text-[0.6875rem] font-medium text-muted-foreground">메타데이터</h4>
          <dl className="divide-y divide-border/50 rounded-md border border-border/70 bg-background/40 px-3 py-1">
            <DetailField label="작성자">
              <ActorChip actor={message.created_by} />
            </DetailField>
            <DetailField label="작성 세션">
              <span className="font-mono">{message.created_session}</span>
            </DetailField>
            <DetailField label="호스트">
              <span className="font-mono">{message.created_host}</span>
            </DetailField>
            <DetailField label="수신 대상">
              {targets.length > 0 ? (
                <span className="flex flex-wrap gap-1">
                  {targets.map((t) => (
                    <Badge key={t} variant="outline" className="font-mono">
                      {t}
                    </Badge>
                  ))}
                </span>
              ) : (
                <span className="text-muted-foreground">전체</span>
              )}
            </DetailField>
            {message.issue ? (
              <DetailField label="연결 이슈">
                <IssueLink issueKey={message.issue} className="inline-flex items-center hover:underline">
                  <IssueKey issueKey={message.issue} className="text-primary" />
                </IssueLink>
              </DetailField>
            ) : null}
            <DetailField label="작성 시각">
              <time dateTime={message.created_at} className="font-mono tabular-nums">
                {formatKstDateTime(message.created_at)} KST
              </time>
            </DetailField>
            <DetailField label="만료 시각">
              <time dateTime={message.expires_at} className="font-mono tabular-nums">
                {formatKstDateTime(message.expires_at)} KST
              </time>
            </DetailField>
            {message.deleted_at ? (
              <DetailField label="삭제 정보">
                <span className="font-mono tabular-nums">
                  {message.deleted_by ? `${message.deleted_by} · ` : ''}
                  {formatKstDateTime(message.deleted_at)} KST
                </span>
              </DetailField>
            ) : null}
          </dl>
        </section>

        <section>
          <h4 className="mb-1.5 text-[0.6875rem] font-medium text-muted-foreground">읽음 확인 ({reads.length})</h4>
          {reads.length === 0 ? (
            <p className="text-xs text-muted-foreground">아직 확인한 수신자가 없습니다.</p>
          ) : (
            <ul className="space-y-1.5">
              {reads.map((read) => (
                <li
                  key={`${read.reader}-${read.read_at}`}
                  className="flex flex-wrap items-center gap-x-2 gap-y-0.5 rounded-md border border-border/60 bg-background/40 px-2.5 py-1.5 text-xs"
                >
                  <span className="font-medium text-foreground">{read.reader}</span>
                  <span className="font-mono text-[0.6875rem] text-muted-foreground">
                    {read.read_by}/{read.read_session}
                  </span>
                  <span className="font-mono text-[0.6875rem] text-muted-foreground">@{read.read_host}</span>
                  <time dateTime={read.read_at} className="ml-auto font-mono text-[0.6875rem] tabular-nums text-muted-foreground">
                    {formatKstDateTime(read.read_at)} KST
                  </time>
                </li>
              ))}
            </ul>
          )}
        </section>

        <section>
          <h4 className="mb-1.5 text-[0.6875rem] font-medium text-muted-foreground">답글 ({replies.length})</h4>
          {replies.length === 0 ? (
            <p className="text-xs text-muted-foreground">답글이 없습니다.</p>
          ) : (
            <ul className="space-y-2">
              {replies.map((reply) => (
                <li key={reply.id} className="rounded-md border border-border/70 bg-background/40 p-2.5 text-xs">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <MessageStateBadge state={reply.state} />
                    <span className="font-medium text-foreground">{reply.title}</span>
                    <span className="ml-auto text-[0.6875rem] text-muted-foreground">{reply.age}</span>
                  </div>
                  <div className="mt-1 flex flex-wrap items-center gap-2 text-[0.6875rem] text-muted-foreground">
                    <ActorChip actor={reply.created_by} />
                    <span className="font-mono">{reply.created_session}</span>
                  </div>
                  {reply.body ? (
                    <div className="mt-2 border-t border-border/50 pt-2">
                      <Markdown source={reply.body} />
                    </div>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </aside>
  )
}

function parsePositiveId(raw: string | null): number | null {
  if (!raw) return null
  const n = Number(raw)
  return Number.isInteger(n) && n > 0 ? n : null
}

export function MessagesPage() {
  const { project, actor } = useAppState()
  const [searchParams, setSearchParams] = useSearchParams()

  const toFilter = searchParams.get('to') ?? ''
  const unreadOnly = searchParams.get('unread') === 'true'
  const includeAll = searchParams.get('all') === 'true'
  const selectedId = parsePositiveId(searchParams.get('id'))

  const listParams = useMemo<MessageListParams>(() => {
    const trimmedTo = toFilter.trim()
    return {
      to: trimmedTo || undefined,
      unread_by: unreadOnly && actor ? actor : undefined,
      all: includeAll ? true : undefined,
      limit: MESSAGE_LIST_LIMIT,
    }
  }, [toFilter, unreadOnly, includeAll, actor])

  const messagesQuery = useMessages(project, listParams)
  const detailQuery = useMessage(project !== null ? selectedId : null)
  const ackMutation = useAckMessage()

  const updateParams = (mutate: (next: URLSearchParams) => void) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        mutate(next)
        return next
      },
      { replace: true },
    )
  }

  const handleToChange = (value: string) => {
    updateParams((next) => {
      if (value.trim()) next.set('to', value)
      else next.delete('to')
    })
  }

  const handleToggleUnread = () => {
    updateParams((next) => {
      if (unreadOnly) next.delete('unread')
      else next.set('unread', 'true')
    })
  }

  const handleToggleAll = () => {
    updateParams((next) => {
      if (includeAll) next.delete('all')
      else next.set('all', 'true')
    })
  }

  const handleSelect = (id: number) => {
    updateParams((next) => {
      next.set('id', String(id))
    })
  }

  const handleCloseDetail = () => {
    updateParams((next) => {
      next.delete('id')
    })
  }

  const handleAck = (id: number) => {
    if (!actor) return
    ackMutation.mutate(
      { id, reader: actor },
      {
        onSuccess: () => {
          toast.success('메시지를 확인 표시했습니다.')
        },
        onError: (err) => {
          toastError(err, '메시지 확인 표시에 실패했습니다')
        },
      },
    )
  }

  if (project === null) {
    return (
      <div className="flex h-full flex-col">
        <PageHeader title="메시지" />
        <EmptyState>프로젝트를 선택한 뒤 메시지 공간을 볼 수 있습니다.</EmptyState>
      </div>
    )
  }

  const items = messagesQuery.data?.items ?? []
  const total = messagesQuery.data?.total

  return (
    <div className="flex h-full flex-col overflow-hidden">
      <PageHeader title="메시지" meta={total !== undefined ? `${total}건` : undefined} />
      <MessageFilterBar
        to={toFilter}
        unreadOnly={unreadOnly}
        includeAll={includeAll}
        onToChange={handleToChange}
        onToggleUnread={handleToggleUnread}
        onToggleAll={handleToggleAll}
      />

      <div className={cn('grid min-h-0 flex-1', selectedId !== null ? 'grid-cols-1 lg:grid-cols-[minmax(0,1fr)_28rem]' : 'grid-cols-1')}>
        <div className="min-h-0 overflow-y-auto">
          {messagesQuery.isPending ? (
            <Loading />
          ) : messagesQuery.error ? (
            <QueryError error={messagesQuery.error} onRetry={() => void messagesQuery.refetch()} />
          ) : items.length === 0 ? (
            <EmptyState>조건에 맞는 메시지가 없습니다.</EmptyState>
          ) : (
            <ul className="divide-y divide-border/60">
              {items.map((msg) => {
                const selected = msg.id === selectedId
                const targets = formatTargets(msg)
                return (
                  <li
                    key={msg.id}
                    className={cn(
                      'flex items-start gap-2 px-4 py-2.5 transition-colors',
                      selected ? 'bg-accent/60' : 'hover:bg-accent/30',
                    )}
                  >
                    <button
                      type="button"
                      onClick={() => handleSelect(msg.id)}
                      aria-pressed={selected}
                      className="min-w-0 flex-1 cursor-pointer text-left outline-none focus-visible:ring-2 focus-visible:ring-ring rounded-sm"
                    >
                      <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <MessageStateBadge state={msg.state} />
                        <span className="font-medium text-xs text-foreground break-words">{msg.title}</span>
                        {targets.length > 0 ? (
                          targets.map((t) => (
                            <Badge key={t} variant="outline" className="font-mono">
                              {t}
                            </Badge>
                          ))
                        ) : (
                          <Badge variant="outline">전체</Badge>
                        )}
                      </span>
                      <span className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-[0.6875rem] text-muted-foreground">
                        <ActorChip actor={msg.created_by} />
                        <span className="font-mono">{msg.created_session}</span>
                        <span className="ml-auto inline-flex items-center gap-2 tabular-nums">
                          <span className="inline-flex items-center gap-1">
                            <MessageSquareIcon className="size-3" aria-hidden="true" />
                            답글 {msg.reply_count}
                          </span>
                          <span>{msg.age}</span>
                        </span>
                      </span>
                    </button>
                    {msg.issue ? (
                      <IssueLink
                        issueKey={msg.issue}
                        className="mt-0.5 inline-flex shrink-0 items-center rounded border border-border/80 bg-background/60 px-1.5 py-0.5 transition-colors hover:border-ring hover:bg-accent"
                        title={`이슈 ${msg.issue} 열기`}
                      >
                        <IssueKey issueKey={msg.issue} className="text-foreground/90" />
                      </IssueLink>
                    ) : null}
                  </li>
                )
              })}
            </ul>
          )}
        </div>

        {selectedId !== null ? (
          <MessageDetailPanel
            message={detailQuery.data}
            isPending={detailQuery.isPending}
            error={detailQuery.error}
            ackPending={ackMutation.isPending}
            canAck={Boolean(actor)}
            onAck={handleAck}
            onClose={handleCloseDetail}
            onRetry={() => void detailQuery.refetch()}
          />
        ) : null}
      </div>
    </div>
  )
}
