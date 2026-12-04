import type { Epic } from './context-types'
import type {
  Activity,
  Actor,
  CommitAttribution,
  DecisionItem,
  EpicWorkSpan,
  Issue,
  IssueSummary,
  RecordSummary,
  Session,
  SessionSummary,
  WorkSpan,
  WorkSpanGitCommit,
  WorkSpanGitRange,
} from './types'

/** 시험용 요약 이슈. 바꿀 필드만 넘긴다. */
export function issueSummary(partial: Partial<IssueSummary> = {}): IssueSummary {
  return {
    key: 'AGB-1',
    project: 'AGB',
    number: 1,
    title: '제목',
    type: 'feature',
    status: 'backlog',
    priority: 'P2',
    labels: [],
    parent: null,
    depends_on: [],
    refs: [],
    recheck_condition: null,
    decision_needed: null,
    topic: null,
    topic_path: null,
    milestone: null,
    milestone_name: null,
    status_reason: null,
    verification_state: 'none',
    verification_note: null,
    verified_at: null,
    verified_by: null,
    version: 1,
    created_at: '2026-10-17T00:00:00.000Z',
    updated_at: '2026-10-17T00:00:00.000Z',
    closed_at: null,
    status_changed_at: '2026-10-17T00:00:00.000Z',
    status_changed_by: 'owner',
    created_by: 'owner',
    updated_by: 'owner',
    dormant: false,
    ...partial,
  }
}

/** 시험용 결정 필요 항목. 바꿀 필드만 넘긴다. */
export function decisionItem(partial: Partial<DecisionItem> = {}): DecisionItem {
  return {
    ...issueSummary(partial),
    waiting_sessions: partial.waiting_sessions ?? [],
  }
}

/** 시험용 세션. 바꿀 필드만 넘긴다. */
export function sessionFixture(partial: Partial<Session> = {}): Session {
  return {
    actor: 'agent-a',
    session_id: 'sess-1',
    named: true,
    first_seen_at: '2026-10-17T06:00:00.000Z',
    last_seen_at: '2026-10-17T07:00:00.000Z',
    last_host: 'host-a',
    last_project: 'APP',
    parent: null,
    role: 'main',
    issue: null,
    location: null,
    location_conflicts: [],
    state: null,
    state_reason: null,
    state_at: null,
    stale: false,
    updated_at: '2026-10-17T07:00:00.000Z',
    ...partial,
  }
}

/** 시험용 활동 기록. 바꿀 필드만 넘긴다. */
export function activityFixture(partial: Partial<Activity> = {}): Activity {
  return {
    id: 1,
    issue: 'APP-12',
    project: 'APP',
    kind: 'commented',
    actor: 'agent-a',
    session_id: 'sess-1',
    client_host: 'host-a',
    at: '2026-10-17T07:05:00.000Z',
    changes: null,
    summary: null,
    comment_kind: null,
    body: '작업 진행 상황을 남깁니다.',
    ...partial,
  }
}

/** 시험용 세션 요약. 바꿀 필드만 넘긴다. */
export function sessionSummaryFixture(partial: Partial<SessionSummary> = {}): SessionSummary {
  return {
    id: 1,
    actor: 'claude',
    session_id: 'sess-1',
    host: 'workstation',
    user_id: 'alice',
    role: 'main',
    stale: false,
    ...partial,
  }
}

/** 시험용 행위자. 바꿀 필드만 넘긴다. */
export function actorFixture(partial: Partial<Actor> = {}): Actor {
  return {
    id: 'claude',
    kind: 'agent',
    active: true,
    updated_at: '2026-12-03T10:00:00.000Z',
    updated_by: 'alice',
    ...partial,
  }
}

/** 시험용 기록 요약. 바꿀 필드만 넘긴다. */
export function recordSummaryFixture(partial: Partial<RecordSummary> = {}): RecordSummary {
  return {
    id: 1,
    project: 'DEMO',
    name: '2026-12-03-1000-decision-sample.md',
    kind: 'decision',
    recorded_at: '2026-12-03T10:00:00.000Z',
    title: '샘플 결정 문서',
    tags: ['design'],
    archived: false,
    imported: false,
    source_path: null,
    sha256: '0123456789abcdef0123456789abcdef',
    size_bytes: 256,
    created_at: '2026-12-03T10:00:00.000Z',
    created_by: 'claude',
    updated_at: '2026-12-03T10:00:00.000Z',
    updated_by: 'claude',
    created_session: sessionSummaryFixture(),
    updated_session: sessionSummaryFixture(),
    ...partial,
  }
}

/** 시험용 전체 이슈(본문 포함). 바꿀 필드만 넘긴다. */
export function issueFixture(partial: Partial<Issue> = {}): Issue {
  return {
    ...issueSummary({ key: 'DEMO-1', project: 'DEMO', number: 1, ...partial }),
    body: partial.body ?? '이슈 본문입니다.',
  }
}

/** 시험용 에픽. 바꿀 필드만 넘긴다. */
export function epicFixture(partial: Partial<Epic> = {}): Epic {
  return {
    id: 1,
    key: 'DEMO-E1',
    project: 'DEMO',
    title: '작업 구간 추적 에픽',
    description: '에픽 설명입니다.',
    status: 'open',
    source_issue_id: null,
    source_issue_key: null,
    closed_at: null,
    created_at: '2026-12-04T01:00:00.000Z',
    updated_at: '2026-12-04T02:00:00.000Z',
    created_by: 'owner',
    updated_by: 'owner',
    created_session: sessionSummaryFixture(),
    updated_session: sessionSummaryFixture(),
    ...partial,
  }
}

/** 시험용 작업 구간 Git 커밋. 바꿀 필드만 넘긴다. */
export function workSpanGitCommitFixture(partial: Partial<WorkSpanGitCommit> = {}): WorkSpanGitCommit {
  return {
    id: 101,
    range_id: 11,
    seq: 0,
    sha: '1111111111111111111111111111111111111111',
    subject: 'feat: 작업 구간 타임라인 추가',
    files_changed: 4,
    committed_at: '2026-12-04T01:15:00.000Z',
    ...partial,
  }
}

/** 시험용 작업 구간 Git 범위. 바꿀 필드만 넘긴다. */
export function workSpanGitRangeFixture(partial: Partial<WorkSpanGitRange> = {}): WorkSpanGitRange {
  return {
    id: 11,
    span_id: 1,
    kind: 'work',
    repo_id: 'github.com/example/demo',
    branch: 'feat/work-span',
    base_sha: '0000000000000000000000000000000000000000',
    head_sha: '1111111111111111111111111111111111111111',
    integration_sha: null,
    commit_count: 1,
    recorded_at: '2026-12-04T01:20:00.000Z',
    commits: [workSpanGitCommitFixture()],
    ...partial,
  }
}

/** 시험용 작업 구간. 바꿀 필드만 넘긴다. */
export function workSpanFixture(partial: Partial<WorkSpan> = {}): WorkSpan {
  return {
    id: 1,
    issue: 'DEMO-1',
    actor: 'claude',
    session_id: 'sess-span-1',
    user_id: 'owner',
    client_host: 'workstation',
    model: 'claude-sonnet-4',
    claim_id: null,
    parent_span_id: null,
    started_at: '2026-12-04T01:00:00.000Z',
    ended_at: '2026-12-04T01:30:00.000Z',
    outcome: 'completed',
    summary: '작업 구간 UI 구현',
    active: false,
    git_ranges: [workSpanGitRangeFixture()],
    ...partial,
  }
}

/** 시험용 에픽 롤업 작업 구간. 바꿀 필드만 넘긴다. */
export function epicWorkSpanFixture(partial: Partial<EpicWorkSpan> = {}): EpicWorkSpan {
  return {
    ...workSpanFixture(partial),
    issue_key: partial.issue_key ?? partial.issue ?? 'DEMO-1',
    issue_title: partial.issue_title ?? '작업 구간 타임라인 UI',
  }
}

/** 시험용 커밋 역조회 항목. 바꿀 필드만 넘긴다. */
export function commitAttributionFixture(partial: Partial<CommitAttribution> = {}): CommitAttribution {
  return {
    sha: '1111111111111111111111111111111111111111',
    subject: 'feat: 작업 구간 타임라인 추가',
    files_changed: 4,
    committed_at: '2026-12-04T01:15:00.000Z',
    matched_by: 'commit',
    repo_id: 'github.com/example/demo',
    branch: 'feat/work-span',
    kind: 'work',
    range_id: 11,
    span_id: 1,
    issue: 'DEMO-1',
    epic_key: 'DEMO-E1',
    actor: 'claude',
    session_id: 'sess-span-1',
    user_id: 'owner',
    client_host: 'workstation',
    model: 'claude-sonnet-4',
    span_started_at: '2026-12-04T01:00:00.000Z',
    span_ended_at: '2026-12-04T01:30:00.000Z',
    span_outcome: 'completed',
    ...partial,
  }
}
