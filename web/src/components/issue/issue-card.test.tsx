import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { issueSummary, sessionSummaryFixture } from '@/api/test-fixtures'
import { IssueCardBody } from './issue-card'

function render(decisionNeeded: string | null): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <IssueCardBody issue={issueSummary({ decision_needed: decisionNeeded })} />
    </MemoryRouter>,
  )
}

describe('IssueCardBody의 결정 필요 표시', () => {
  it('결정 필요가 있으면 표시를 달고 질문을 설명으로 보인다', () => {
    const html = render('캐시를 Redis로 할지')
    expect(html).toContain('>결정 필요</span>')
    expect(html).toContain('캐시를 Redis로 할지')
  })
  it('결정 필요가 없으면 표시가 없다', () => {
    expect(render(null)).not.toContain('결정 필요')
  })
})

describe('IssueCardBody의 오래됨 표시', () => {
  const html = (dormant: boolean) =>
    renderToStaticMarkup(
      <MemoryRouter>
        <IssueCardBody issue={issueSummary({ dormant })} />
      </MemoryRouter>,
    )
  it('오래된 이슈에만 표시를 단다', () => {
    expect(html(true)).toContain('>오래됨</span>')
    expect(html(false)).not.toContain('오래됨')
  })
})

describe('IssueCardBody의 검증 필요 표시', () => {
  const html = (verification_state: 'none' | 'pending' | 'verified', verification_note: string | null = null) =>
    renderToStaticMarkup(
      <MemoryRouter>
        <IssueCardBody issue={issueSummary({ verification_state, verification_note })} />
      </MemoryRouter>,
    )

  it('pending 상태에만 검증 필요 배지를 단다', () => {
    const out = html('pending', '모바일 레이아웃 확인')
    expect(out).toContain('>검증 필요</span>')
    expect(out).toContain('모바일 레이아웃 확인')
    expect(html('none')).not.toContain('검증 필요')
    expect(html('verified')).not.toContain('검증 필요')
  })
})

describe('IssueCardBody의 세션 귀속 표시', () => {
  it('점유 세션과 stale 상태를 카드에 표시한다', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <IssueCardBody
          issue={issueSummary({
            key: 'DEMO-20',
            project: 'DEMO',
            claimed_session: sessionSummaryFixture({
              actor: 'claude',
              session_id: 'sess-card-1',
              host: 'devbox',
              user_id: 'alice',
              stale: false,
            }),
          })}
        />
      </MemoryRouter>,
    )
    expect(html).toContain('점유')
    expect(html).toContain('claude/sess-card-1')
    expect(html).toContain('지시 alice')
  })
})
