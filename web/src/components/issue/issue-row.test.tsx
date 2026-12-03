import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { issueSummary, sessionSummaryFixture } from '@/api/test-fixtures'
import { IssueRow } from './issue-row'

function render(decisionNeeded: string | null, compact?: boolean, labels: string[] = []): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <IssueRow issue={issueSummary({ decision_needed: decisionNeeded, labels })} compact={compact} />
    </MemoryRouter>,
  )
}

/** 제목이 든 칸. 좁아지면 줄어드는 칸이라 넘치는 표시를 담으면 옆 항목과 겹친다. */
function titleCell(html: string): string {
  const m = html.match(/<div class="min-w-0 flex-1">([\s\S]*?)<\/div><\/div>/)
  return m ? m[1] : ''
}

describe('IssueRow의 오래됨 표시', () => {
  const html = (dormant: boolean, compact?: boolean) =>
    renderToStaticMarkup(
      <MemoryRouter>
        <IssueRow issue={issueSummary({ dormant })} compact={compact} />
      </MemoryRouter>,
    )
  it('오래된 이슈에만 표시를 단다', () => {
    expect(html(true)).toContain('>오래됨</span>')
    expect(html(false)).not.toContain('오래됨')
  })
  it('좁은 행에도 같은 표시를 단다', () => {
    expect(html(true, true)).toContain('>오래됨</span>')
  })
  it('표시는 줄어드는 제목 칸 밖에 둔다', () => {
    expect(titleCell(html(true))).not.toContain('오래됨')
  })
})

describe('IssueRow의 결정 필요 표시', () => {
  it('결정 필요가 있으면 표시를 달고 질문을 설명으로 보인다', () => {
    const html = render('캐시를 Redis로 할지')
    expect(html).toContain('>결정 필요</span>')
    expect(html).toContain('캐시를 Redis로 할지')
  })
  it('결정 필요가 없으면 표시가 없다', () => {
    expect(render(null)).not.toContain('결정 필요')
  })
  it('좁은 행에도 같은 표시를 단다', () => {
    expect(render('질문', true)).toContain('>결정 필요</span>')
    expect(render(null, true)).not.toContain('결정 필요')
  })
  it('결정 필요 표시는 줄어드는 제목 칸 밖에 둔다', () => {
    const html = render('질문', true, ['api'])
    expect(titleCell(html)).not.toContain('결정 필요')
    expect(html).toContain('>결정 필요</span>')
  })
  it('좁은 행은 라벨을 보이지 않아 제목 자리를 남긴다', () => {
    expect(render(null, true, ['api', 'web'])).not.toContain('>api<')
    expect(render(null, false, ['api', 'web'])).toContain('>api<')
  })
})

describe('IssueRow의 검증 필요 표시', () => {
  const html = (verification_state: 'none' | 'pending' | 'verified', verification_note: string | null = null, compact?: boolean) =>
    renderToStaticMarkup(
      <MemoryRouter>
        <IssueRow issue={issueSummary({ verification_state, verification_note })} compact={compact} />
      </MemoryRouter>,
    )

  it('pending 상태에만 검증 필요 배지를 달고 메모가 있으면 설명으로 보인다', () => {
    const out = html('pending', '결제 페이지 실기기 확인')
    expect(out).toContain('>검증 필요</span>')
    expect(out).toContain('결제 페이지 실기기 확인')
  })
  it('none과 verified 상태에는 행에 배지를 달지 않는다', () => {
    expect(html('none')).not.toContain('검증 필요')
    expect(html('verified', '확인 완료')).not.toContain('검증 필요')
    expect(html('verified', '확인 완료')).not.toContain('검증 완료')
  })
  it('좁은 행에도 pending 배지는 제목 칸 밖에 둔다', () => {
    const out = html('pending', null, true)
    expect(out).toContain('>검증 필요</span>')
    expect(titleCell(out)).not.toContain('검증 필요')
  })
})

describe('IssueRow의 세션 귀속 표시', () => {
  it('점유 세션이 있으면 제목 칸 밖에 점유 배지와 stale 상태를 표시한다', () => {
    const out = renderToStaticMarkup(
      <MemoryRouter>
        <IssueRow
          issue={issueSummary({
            key: 'DEMO-10',
            project: 'DEMO',
            claimed_session: sessionSummaryFixture({
              actor: 'codex',
              session_id: 'sess-claim-1',
              host: 'workstation',
              user_id: 'alice',
              stale: true,
            }),
          })}
        />
      </MemoryRouter>,
    )
    expect(out).toContain('점유')
    expect(out).toContain('codex/sess-claim-1')
    expect(out).toContain('멈춤')
    expect(out).toContain('호스트 workstation')
    expect(out).toContain('지시 alice')
    expect(titleCell(out)).not.toContain('codex/sess-claim-1')
  })

  it('점유 세션이 없으면 최근 작업·완료·생성 세션 중 우선 순위 세션을 표시한다', () => {
    const out = renderToStaticMarkup(
      <MemoryRouter>
        <IssueRow
          issue={issueSummary({
            key: 'DEMO-11',
            project: 'DEMO',
            status: 'done',
            completed_session: sessionSummaryFixture({
              actor: 'claude',
              session_id: 'sess-finish',
              host: 'devbox',
              user_id: 'alice',
              stale: false,
            }),
          })}
        />
      </MemoryRouter>,
    )
    expect(out).toContain('완료')
    expect(out).toContain('claude/sess-finish')
  })
})
