import { Link } from 'react-router'
import type { SessionSummary } from '@/api/types'
import { formatSessionSummaryTitle, shortSessionId } from '@/lib/session-attribution'
import { sessionDetailPath } from '@/lib/session-tree'
import { cn } from '@/lib/utils'

export interface SessionBadgeProps {
  session: SessionSummary
  /** 앞에 붙일 역할 라벨(예: '점유', '작업', '완료', '생성', '수정'). */
  label?: string
  /** 좁은 행·카드에서는 actor/짧은 session_id와 stale 상태만 표시하고 전체 정보는 title에 둔다. */
  compact?: boolean
  /** stacked는 사이드바용 2줄 표시(세션 ID + 호스트·지시 사용자). */
  layout?: 'inline' | 'stacked'
  /** 세션 상세 화면으로 이동하는 링크를 붙인다. <a> 안에서는 false로 둔다. */
  link?: boolean
  className?: string
}

/** 세션 귀속 요약 배지. actor, session_id, host, user_id, stale 상태를 일관되게 표현한다. */
export function SessionBadge({
  session,
  label,
  compact = false,
  layout = 'inline',
  link = false,
  className,
}: SessionBadgeProps) {
  const title = formatSessionSummaryTitle(session, label)
  const isClaim = label === '점유'
  const dotClass = session.stale ? 'bg-amber-400' : 'bg-emerald-400'
  const shortId = shortSessionId(session.session_id, compact ? 14 : 24)
  const sessionText = `${session.actor}/${shortId}`

  const sessionNode = link ? (
    <Link
      to={sessionDetailPath({ actor: session.actor, session_id: session.session_id })}
      className="font-mono text-foreground/90 hover:text-primary hover:underline break-all"
    >
      {sessionText}
    </Link>
  ) : (
    <span className="truncate font-mono text-foreground/90">{sessionText}</span>
  )

  if (layout === 'stacked') {
    return (
      <div
        title={title}
        className={cn(
          'rounded-md border px-2 py-1.5 text-[0.6875rem] leading-tight',
          session.stale
            ? 'border-amber-500/35 bg-amber-500/[0.06]'
            : isClaim
              ? 'border-emerald-500/35 bg-emerald-500/[0.06]'
              : 'border-border/70 bg-background/40',
          className,
        )}
      >
        <div className="flex flex-wrap items-center gap-1.5">
          <span className={cn('size-1.5 shrink-0 rounded-full', dotClass)} aria-hidden="true" />
          {label ? <span className="shrink-0 font-medium text-muted-foreground">{label}</span> : null}
          {sessionNode}
          {session.stale ? (
            <span className="ml-auto shrink-0 rounded bg-amber-500/20 px-1 py-px text-[0.625rem] font-medium text-amber-300">
              멈춤
            </span>
          ) : null}
        </div>
        {session.host || session.user_id ? (
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[0.625rem] text-muted-foreground">
            {session.host ? <span className="font-mono">호스트 {session.host}</span> : null}
            {session.user_id ? <span>지시 {session.user_id}</span> : null}
          </div>
        ) : null}
      </div>
    )
  }

  return (
    <span
      title={title}
      className={cn(
        'inline-flex max-w-full items-center gap-1 rounded-md border px-1.5 py-0.5 text-[0.625rem] leading-tight',
        session.stale
          ? 'border-amber-500/35 bg-amber-500/10 text-amber-200/90'
          : isClaim
            ? 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200/90'
            : 'border-border/80 bg-muted/50 text-muted-foreground',
        className,
      )}
    >
      <span className={cn('size-1.5 shrink-0 rounded-full', dotClass)} aria-hidden="true" />
      {label ? <span className="shrink-0 text-muted-foreground">{label}</span> : null}
      {sessionNode}
      {!compact && session.host ? <span className="shrink-0 font-mono text-muted-foreground">@{session.host}</span> : null}
      {!compact && session.user_id ? <span className="shrink-0 text-muted-foreground">지시 {session.user_id}</span> : null}
      {session.stale ? <span className="shrink-0 font-medium text-amber-300">멈춤</span> : null}
    </span>
  )
}
