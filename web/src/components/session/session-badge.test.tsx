import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { sessionSummaryFixture } from '@/api/test-fixtures'
import { SessionBadge } from './session-badge'

describe('SessionBadge', () => {
  it('활성 세션의 라벨, actor/session_id, 호스트, 지시 사용자를 표시한다', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <SessionBadge
          session={sessionSummaryFixture({
            actor: 'claude',
            session_id: 'sess-alpha-1',
            host: 'workstation',
            user_id: 'alice',
            stale: false,
          })}
          label="점유"
        />
      </MemoryRouter>,
    )
    expect(html).toContain('점유')
    expect(html).toContain('claude/sess-alpha-1')
    expect(html).toContain('workstation')
    expect(html).toContain('alice')
    expect(html).toContain('bg-emerald-400')
    expect(html).not.toContain('>멈춤<')
  })

  it('stale 세션은 멈춤 상태와 경고 스타일로 구분해 표시한다', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <SessionBadge
          session={sessionSummaryFixture({
            actor: 'codex',
            session_id: 'sess-stale-9',
            host: 'buildbox',
            user_id: 'bob',
            stale: true,
          })}
          label="점유"
          compact
        />
      </MemoryRouter>,
    )
    expect(html).toContain('codex/sess-stale-9')
    expect(html).toContain('멈춤')
    expect(html).toContain('bg-amber-400')
    expect(html).toContain('호스트 buildbox')
    expect(html).toContain('지시 bob')
  })

  it('stacked + link 모드는 세션 상세 링크와 호스트·지시 사용자 메타 줄을 함께 렌더링한다', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <SessionBadge
          session={sessionSummaryFixture({
            actor: 'claude',
            session_id: 'sess-detail',
            host: 'dev-host',
            user_id: 'alice',
            stale: false,
          })}
          layout="stacked"
          link
        />
      </MemoryRouter>,
    )
    expect(html).toContain('href="/sessions?actor=claude&amp;session=sess-detail"')
    expect(html).toContain('호스트 dev-host')
    expect(html).toContain('지시 alice')
  })
})
