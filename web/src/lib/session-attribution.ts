import type { IssueSummary, SessionSummary } from '@/api/types'

/** 긴 세션 ID를 지정 길이로 줄인다. */
export function shortSessionId(sessionId: string, max = 16): string {
  if (sessionId.length <= max) return sessionId
  return `${sessionId.slice(0, max)}…`
}

/** 세션 요약 배지의 title(툴팁) 문자열을 만든다. */
export function formatSessionSummaryTitle(session: SessionSummary, label?: string): string {
  const parts: string[] = []
  const head = `${session.actor}/${session.session_id}`
  parts.push(label ? `${label} ${head}` : head)
  if (session.host) parts.push(`호스트 ${session.host}`)
  if (session.user_id) parts.push(`지시 ${session.user_id}`)
  if (session.role) parts.push(`역할 ${session.role}`)
  parts.push(session.stale ? '멈춤' : '활성')
  return parts.join(' · ')
}

export interface LabeledSessionSummary {
  label: string
  session: SessionSummary
}

/** 목록·보드 카드처럼 한 개만 표시할 때 가장 중요한 세션 귀속을 고른다. */
export function primaryIssueSession(issue: IssueSummary): LabeledSessionSummary | null {
  if (issue.claimed_session) return { label: '점유', session: issue.claimed_session }
  if ((issue.status === 'done' || issue.status === 'review') && issue.completed_session) {
    return { label: '완료', session: issue.completed_session }
  }
  if (issue.last_worked_session) return { label: '작업', session: issue.last_worked_session }
  if (issue.created_session) return { label: '생성', session: issue.created_session }
  return null
}
