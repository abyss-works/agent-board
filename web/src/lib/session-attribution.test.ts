import { describe, expect, it } from 'vitest'
import { issueSummary } from '@/api/test-fixtures'
import type { SessionSummary } from '@/api/types'
import { formatSessionSummaryTitle, primaryIssueSession, shortSessionId } from './session-attribution'

const summary = (partial: Partial<SessionSummary> = {}): SessionSummary => ({
  id: 1,
  actor: 'claude',
  session_id: 'sess-alpha-01',
  host: 'workstation',
  user_id: 'alice',
  role: 'main',
  stale: false,
  ...partial,
})

describe('shortSessionId', () => {
  it('길이 이내면 그대로 두고 넘으면 말줄임표를 붙인다', () => {
    expect(shortSessionId('sess-1', 12)).toBe('sess-1')
    expect(shortSessionId('abcdefghijklmnop', 10)).toBe('abcdefghij…')
  })
})

describe('formatSessionSummaryTitle', () => {
  it('행위자, 세션 ID, 호스트, 지시 사용자, 역할, 활성/멈춤 상태를 포함한다', () => {
    const active = formatSessionSummaryTitle(summary({ stale: false }), '점유')
    expect(active).toContain('점유')
    expect(active).toContain('claude/sess-alpha-01')
    expect(active).toContain('workstation')
    expect(active).toContain('alice')
    expect(active).toContain('main')
    expect(active).toContain('활성')

    const stale = formatSessionSummaryTitle(summary({ stale: true, user_id: undefined, role: undefined }))
    expect(stale).toContain('멈춤')
    expect(stale).not.toContain('지시')
  })
})

describe('primaryIssueSession', () => {
  it('점유 세션이 있으면 최우선으로 반환한다', () => {
    const claimed = summary({ id: 10, actor: 'codex', session_id: 'sess-claim' })
    const created = summary({ id: 1, actor: 'alice', session_id: 'web-1' })
    const res = primaryIssueSession(issueSummary({ key: 'DEMO-1', project: 'DEMO', claimed_session: claimed, created_session: created }))
    expect(res).toEqual({ label: '점유', session: claimed })
  })

  it('done 또는 review 상태이고 점유가 없으면 완료 세션을 우선 반환한다', () => {
    const completed = summary({ id: 11, actor: 'claude', session_id: 'sess-done' })
    const worked = summary({ id: 10, actor: 'claude', session_id: 'sess-work' })
    const res = primaryIssueSession(
      issueSummary({ key: 'DEMO-2', project: 'DEMO', status: 'done', completed_session: completed, last_worked_session: worked }),
    )
    expect(res).toEqual({ label: '완료', session: completed })
  })

  it('점유와 완료가 없으면 최근 작업 세션, 그다음 생성 세션 순으로 고른다', () => {
    const worked = summary({ id: 12, actor: 'claude', session_id: 'sess-work' })
    const created = summary({ id: 1, actor: 'alice', session_id: 'web-1' })
    expect(primaryIssueSession(issueSummary({ key: 'DEMO-3', project: 'DEMO', last_worked_session: worked, created_session: created }))).toEqual({
      label: '작업',
      session: worked,
    })
    expect(primaryIssueSession(issueSummary({ key: 'DEMO-4', project: 'DEMO', created_session: created }))).toEqual({
      label: '생성',
      session: created,
    })
    expect(primaryIssueSession(issueSummary({ key: 'DEMO-5', project: 'DEMO' }))).toBeNull()
  })
})
