import { renderToStaticMarkup } from 'react-dom/server'
import { MemoryRouter } from 'react-router'
import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import {
  epicWorkSpanFixture,
  workSpanFixture,
  workSpanGitCommitFixture,
  workSpanGitRangeFixture,
} from '@/api/test-fixtures'
import { WorkSpanTimeline } from './work-span-timeline'

describe('WorkSpanTimeline', () => {
  it('작업 구간의 세션 배지, 모델, 요약, 시각·소요 시간, 다중 저장소 Git 범위와 커밋을 표시한다', () => {
    const span = workSpanFixture({
      id: 10,
      issue: 'DEMO-42',
      actor: 'claude',
      session_id: 'sess-alpha',
      user_id: 'owner',
      client_host: 'workstation',
      model: 'claude-sonnet-4',
      started_at: '2026-12-04T01:00:00.000Z',
      ended_at: '2026-12-04T01:25:00.000Z',
      outcome: 'completed',
      summary: '다중 저장소 타임라인 구현 완료',
      active: false,
      git_ranges: [
        workSpanGitRangeFixture({
          id: 21,
          kind: 'work',
          repo_id: 'github.com/example/demo-api',
          branch: 'feat/span-api',
          base_sha: 'aaaaaaa111111111111111111111111111111111',
          head_sha: 'bbbbbbb222222222222222222222222222222222',
          integration_sha: null,
          commit_count: 2,
          commits: [
            workSpanGitCommitFixture({
              id: 201,
              seq: 0,
              sha: 'bbbbbbb222222222222222222222222222222222',
              subject: 'feat: 스팬 목록 엔드포인트 추가',
              files_changed: 3,
            }),
          ],
        }),
        workSpanGitRangeFixture({
          id: 22,
          kind: 'merged',
          repo_id: 'github.com/example/demo-web',
          branch: 'dev',
          base_sha: 'ccccccc333333333333333333333333333333333',
          head_sha: 'ddddddd444444444444444444444444444444444',
          integration_sha: 'eeeeeee555555555555555555555555555555555',
          commit_count: 1,
          commits: [
            workSpanGitCommitFixture({
              id: 202,
              seq: 0,
              sha: 'ddddddd444444444444444444444444444444444',
              subject: 'feat: 웹 타임라인 컴포넌트 구현',
              files_changed: 5,
            }),
          ],
        }),
      ],
    })

    const html = renderToStaticMarkup(
      <MemoryRouter>
        <WorkSpanTimeline spans={[span]} defaultExpanded />
      </MemoryRouter>,
    )

    expect(html).toContain('완료')
    expect(html).toContain('claude/sess-alpha')
    expect(html).toContain('@workstation')
    expect(html).toContain('지시 owner')
    expect(html).toContain('claude-sonnet-4')
    expect(html).toContain('다중 저장소 타임라인 구현 완료')
    expect(html).toContain('(25분)')
    expect(html).toContain('github.com/example/demo-api')
    expect(html).toContain('feat/span-api')
    expect(html).toContain('aaaaaaa..bbbbbbb')
    expect(html).toContain('2커밋')
    expect(html).toContain('전체 2건 중 1건')
    expect(html).toContain('feat: 스팬 목록 엔드포인트 추가')
    expect(html).toContain('3파일')
    expect(html).toContain('github.com/example/demo-web')
    expect(html).toContain('병합')
    expect(html).toContain('통합 eeeeeee')
    expect(html).toContain('feat: 웹 타임라인 컴포넌트 구현')
    expect(html).toContain('5파일')
  })

  it('진행 중인 작업 구간과 에픽 롤업 이슈 키 링크를 렌더링한다', () => {
    const activeSpan = epicWorkSpanFixture({
      id: 11,
      issue: 'DEMO-7',
      issue_key: 'DEMO-7',
      issue_title: '세션 상세 연동',
      actor: 'codex',
      session_id: 'sess-active',
      ended_at: null,
      outcome: null,
      active: true,
      git_ranges: [],
    })

    const html = renderToStaticMarkup(
      <MemoryRouter>
        <WorkSpanTimeline spans={[activeSpan]} showIssue />
      </MemoryRouter>,
    )

    expect(html).toContain('진행 중')
    expect(html).toContain('DEMO-7')
    expect(html).toContain('세션 상세 연동')
    expect(html).toContain('href="/issues/DEMO-7"')
    expect(html).toContain('codex/sess-active')
  })

  it('SQLite 단독 모드(501)에서는 오류 대신 PostgreSQL 전용 안내를 표시한다', () => {
    const err = new ApiError(501, 'not_implemented', '작업 구간 API는 PostgreSQL 저장소에서만 지원합니다.', [
      { reason: 'postgres_required', message: 'PostgreSQL 백엔드가 필요합니다.' },
    ])

    const html = renderToStaticMarkup(
      <MemoryRouter>
        <WorkSpanTimeline error={err} />
      </MemoryRouter>,
    )

    expect(html).toContain('PostgreSQL 저장소 전용 기능입니다')
    expect(html).toContain('SQLite 단독 모드')
    expect(html).not.toContain('오류 501')
  })

  it('빈 목록과 일반 API 오류 상태를 구분해 표시한다', () => {
    const emptyHtml = renderToStaticMarkup(
      <MemoryRouter>
        <WorkSpanTimeline spans={[]} emptyMessage="기록된 구간이 없습니다." />
      </MemoryRouter>,
    )
    expect(emptyHtml).toContain('기록된 구간이 없습니다.')

    const errorHtml = renderToStaticMarkup(
      <MemoryRouter>
        <WorkSpanTimeline error={new ApiError(500, 'internal', '서버 내부 오류')} />
      </MemoryRouter>,
    )
    expect(errorHtml).toContain('오류 500')
    expect(errorHtml).toContain('서버 내부 오류')
  })
})
