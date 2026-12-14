// agent-board REST API 응답 타입. 기준은 서버의 `internal/api`와 `internal/model`이다.

export type IssueType = 'feature' | 'bug' | 'design' | 'idea' | 'observation'
export type IssueStatus = 'backlog' | 'doing' | 'review' | 'done' | 'cancelled' | 'deleted'
export type ProjectStatus = 'active' | 'archived' | 'deleted'
export type ScopeKind = 'project' | 'global' | 'personal'
export type Priority = 'P0' | 'P1' | 'P2' | 'P3'
export type VerificationState = 'none' | 'pending' | 'verified'
export type ActorKind = 'user' | 'agent'
export type ActivityKind = 'created' | 'updated' | 'commented'
/** 지식이 담긴 댓글의 종류. 진행 기록에는 없다. */
export type CommentKind = 'decision' | 'finding' | 'lesson'
export type TopicStatus = 'active' | 'deleted'
export type MilestoneStatus = 'open' | 'closed' | 'deleted'
export type DeviceAuthorizationStatus = 'pending' | 'approved' | 'denied'
/** 기록 문서의 종류. 저장소가 정하는 문자열이다. 알려진 종류는 DOCUMENT_KINDS에 있다. */
export type DocumentKind = string
export type DocumentState = 'current' | 'superseded' | 'archived'
/** GET /v1/tokens의 status 질의 값. 활성이 서버 기본이다. */
export type ActorTokenFilter = 'active' | 'revoked' | 'all'
export type SessionRole = 'main' | 'subagent' | 'runner'
export type SessionState = 'waiting_approval' | 'waiting_input' | 'waiting_external'
export type SpanOutcome = 'completed' | 'handed_off' | 'abandoned' | 'expired' | 'taken_over'
export type SpanGitKind = 'work' | 'merged'
export type MessageState = 'active' | 'expired' | 'deleted'

export const ISSUE_TYPES: IssueType[] = ['feature', 'bug', 'design', 'idea', 'observation']
export const ISSUE_STATUSES: IssueStatus[] = ['backlog', 'doing', 'review', 'done', 'cancelled', 'deleted']
export const OPEN_STATUSES: IssueStatus[] = ['backlog', 'doing', 'review']
export const PRIORITIES: Priority[] = ['P0', 'P1', 'P2', 'P3']
export const VERIFICATION_STATES: VerificationState[] = ['none', 'pending', 'verified']
export const PROJECT_STATUSES: ProjectStatus[] = ['active', 'archived', 'deleted']
export const ACTIVITY_KINDS: ActivityKind[] = ['created', 'updated', 'commented']
export const MILESTONE_STATUSES: MilestoneStatus[] = ['open', 'closed', 'deleted']
/** 이름과 순서를 아는 종류. 이 밖의 종류도 올 수 있다. */
export const DOCUMENT_KINDS: DocumentKind[] = ['decision', 'incident', 'report', 'implementation', 'other']
export const DOCUMENT_STATES: DocumentState[] = ['current', 'superseded', 'archived']
export const SESSION_ROLES: SessionRole[] = ['main', 'subagent', 'runner']
export const SESSION_STATES: SessionState[] = ['waiting_approval', 'waiting_input', 'waiting_external']
export const SPAN_OUTCOMES: SpanOutcome[] = ['completed', 'handed_off', 'abandoned', 'expired', 'taken_over']
export const SPAN_GIT_KINDS: SpanGitKind[] = ['work', 'merged']
export const MESSAGE_STATES: MessageState[] = ['active', 'expired', 'deleted']

export interface SessionSummary {
  id: number
  actor: string
  session_id: string
  host: string
  user_id?: string
  role?: string
  stale: boolean
}

export interface Project {
  key: string
  name: string
  scope_kind?: ScopeKind
  owner_user_id?: string
  status: ProjectStatus
  created_at: string
  updated_at: string
  created_by: string
  updated_by: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
}

/** 프로젝트의 두 단계 분류. 상위가 없으면 대주제, 있으면 그 아래 주제다. */
export interface Topic {
  id: number
  project: string
  name: string
  parent: number | null
  /** `대주제/주제` 또는 `대주제` */
  path: string
  status: TopicStatus
  created_at: string
  updated_at: string
  created_by: string
  updated_by: string
}

/** 마일스톤의 진행. 취소·삭제한 이슈를 뺀 이슈 수(total)와 그중 완료한 수(done)다. 조회할 때마다 서버가 계산한다. */
export interface MilestoneProgress {
  total: number
  done: number
}

/** 프로젝트의 출시나 목표 단위로 이슈를 묶는다. */
export interface Milestone {
  id: number
  project: string
  name: string
  description: string
  /** `YYYY-MM-DD`. 정하지 않았으면 null이다. */
  target_date: string | null
  status: MilestoneStatus
  progress: MilestoneProgress
  /** 닫은 시각. 열려 있으면 null이다. */
  closed_at: string | null
  created_at: string
  updated_at: string
  created_by: string
  updated_by: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
}

/** 목록, 보드, 큐, 현황에 담기는 요약 이슈. 본문이 없다. */
export interface IssueSummary {
  key: string
  project: string
  number: number
  title: string
  type: IssueType
  status: IssueStatus
  priority: Priority
  labels: string[]
  parent: string | null
  depends_on: string[]
  refs: string[]
  recheck_condition: string | null
  /** 사용자에게 결정을 구하는 질문(1~500자). 결정을 기다리지 않으면 null이다. 종류와 상태에 관계없이 쓸 수 있다. */
  decision_needed: string | null
  /** 이슈에 붙은 주제의 ID. 대주제와 주제 어느 쪽이든 붙일 수 있다. */
  topic: number | null
  /** `대주제/주제` 또는 `대주제`. 주제가 없으면 null이다. */
  topic_path: string | null
  /** 이슈가 속한 에픽의 ID와 키. 없으면 생략되거나 null이다. */
  epic_id?: number | null
  epic_key?: string | null
  /** 이슈가 속한 마일스톤의 ID. 마일스톤은 하나만 붙는다. */
  milestone: number | null
  /** 마일스톤 이름. 마일스톤이 없으면 null이다. 삭제된 마일스톤이어도 이름이 온다. */
  milestone_name: string | null
  /** 마지막 상태 변경의 사유. 상태를 바꾼 적이 없으면 null이다. */
  status_reason: string | null
  /** 릴리즈 전 사용자 검증 게이트 상태. pending은 마일스톤 닫기와 릴리즈를 막는다. */
  verification_state: VerificationState
  /** 사용자가 확인할 내용 메모. 없으면 null이다. */
  verification_note: string | null
  /** 사용자가 검증 완료한 시각과 행위자. 검증 완료가 아니면 둘 다 null이다. */
  verified_at: string | null
  verified_by: string | null
  version: number
  created_at: string
  updated_at: string
  closed_at: string | null
  status_changed_at: string
  status_changed_by: string
  created_by: string
  updated_by: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
  claimed_session?: SessionSummary | null
  last_worked_session?: SessionSummary | null
  completed_session?: SessionSummary | null
  status_changed_session?: SessionSummary | null
  verified_session?: SessionSummary | null
  /** 이슈에 기록된 작업 구간 수. 없으면 생략된다(0으로 취급). */
  work_span_count?: number
  /** 이슈에 귀속된 Git 커밋 수. 없으면 생략된다(0으로 취급). */
  git_commit_count?: number
  /** 열린 이슈가 30일 넘게 활동(수정, 댓글)이 없었다. 서버가 읽을 때 계산한다. */
  dormant: boolean
  /** q 검색일 때만 붙는다. 일치 부분은 [ ]로 감싼다. */
  snippet?: string
}

export interface Issue extends IssueSummary {
  body: string
}

export interface QueueItem extends IssueSummary {
  ready: boolean
  blocked_by: string[]
}

/** 실행 가능 이슈 큐(GET /v1/projects/{key}/ready) 항목. */
export interface ReadyIssue {
  id: number
  key: string
  title: string
  type: IssueType
  status: IssueStatus
  priority: Priority
  epic_key: string | null
  milestone_id: number | null
  claimed_by: string | null
  claimed_session?: SessionSummary | null
  unblocked_dependencies: number
}

/** 진행 중인 이슈를 점유한 세션. 마지막 활동은 그 세션이 어느 이슈에든 남긴 기록이다. */
export interface Holder {
  actor: string
  session_id: string
  last_active_at: string
  /** 마지막 활동에서 2시간이 지났다 */
  stale: boolean
}

export interface DoingItem extends IssueSummary {
  holder: Holder
}

/** 결정이 필요한 이슈와 이 이슈에 연결된 대기 세션 목록. */
export interface DecisionItem extends IssueSummary {
  waiting_sessions: Session[]
}

/** 이슈 종류별 본문 템플릿. 에이전트가 만드는 이슈는 서버가 body의 `## 제목`을 순서대로 검사한다. */
export interface Template {
  type: IssueType
  /** 이슈 제목을 쓰는 규칙 */
  title_rule: string
  /** body의 `## ` 제목들 */
  headings: string[]
  body: string
}

export interface Change {
  from?: unknown
  to?: unknown
}

export interface Activity {
  id: number
  issue: string
  project: string
  kind: ActivityKind
  actor: string
  session_id: string
  client_host: string
  user_id?: string | null
  at: string
  changes: Record<string, Change> | null
  /** 댓글의 한 줄 요약. 요약 없는 댓글과 댓글이 아닌 기록은 null이다. */
  summary: string | null
  /** 지식이 담긴 댓글의 종류. 진행 기록과 댓글이 아닌 기록은 null이다. */
  comment_kind: CommentKind | null
  body: string | null
}

export interface Actor {
  id: string
  kind: ActorKind
  active: boolean
  updated_at?: string | null
  updated_by?: string | null
}

/** POST /v1/actors 본문 */
export interface ActorCreate {
  id: string
  kind: ActorKind
}

/** PATCH /v1/actors/{id} 본문 */
export interface ActorPatch {
  active: boolean
}

/** 행위자와 세션 ID로 특정하는 세션 참조. */
export interface SessionRef {
  actor: string
  session_id: string
}

/** 세션이 마지막으로 보고한 작업 위치. 보고하지 않은 필드는 null이다. */
export interface SessionLocation {
  repo_remote: string | null
  branch: string | null
  worktree: string | null
  head: string | null
  dirty_count: number | null
  reported_at: string | null
}

/** 에이전트 세션. last_project, stale, location_conflicts는 서버가 조회할 때 계산하고, children은 단건 조회에만 붙는다. */
export interface Session {
  id?: number
  actor: string
  session_id: string
  user_id?: string | null
  named: boolean
  first_seen_at: string
  last_seen_at: string
  last_host: string
  last_project: string | null
  parent: SessionRef | null
  role: SessionRole | null
  issue: string | null
  location: SessionLocation | null
  location_conflicts: SessionRef[]
  state: SessionState | null
  state_reason: string | null
  state_at: string | null
  stale: boolean
  updated_at: string
  children?: Session[]
}

/** CLI가 만든 기기 승인 요청. 사용자가 코드를 확인하고 승인하거나 거부한다. 서버 메모리에만 있고 600초 뒤 만료한다. */
export interface DeviceAuthorization {
  /** `XXXX-XXXX` */
  user_code: string
  /** 토큰을 받을 에이전트 행위자 */
  actor: string
  /** 요청을 보낸 기기 이름 */
  client_host: string
  status: DeviceAuthorizationStatus
  /** 승인 시 새 agent 행위자로 자동 등록되는지 여부 */
  new_actor?: boolean
  created_at: string
  expires_at: string
}

/** 기기 승인으로 발급한 행위자 토큰. 토큰 값은 발급 응답에서만 보이므로 여기에는 없다. */
export interface ActorToken {
  id: number
  actor: string
  client_host: string
  created_at: string
  /** 기기 승인을 한 행위자 */
  created_by: string
  /** 그 토큰으로 인증한 마지막 요청의 시각. 쓴 적이 없으면 null이다. */
  last_used_at: string | null
  /** 폐기한 시각과 폐기한 행위자. 폐기되지 않았으면 둘 다 null이다. */
  revoked_at: string | null
  revoked_by: string | null
  /** 폐기한 요청의 세션과 기기. 폐기되지 않았거나 기록이 없던 때의 폐기는 null이다. */
  revoked_session: string | null
  revoked_host: string | null
}

/** 기록 문서. 원문은 고치지 않고, 아카이브 표시와 관계만 전용 엔드포인트로 고친다. */
export interface RecordDocument {
  project: string
  /** 일반 문서는 파일명 `yyyy-mm-dd-HHMM-<kind>-<slug>.md`, 가져온 문서는 경로 */
  name: string
  kind: DocumentKind
  /** 등록 때 정한 date, title. 없으면 null이다. */
  date: string | null
  title: string | null
  tags: string[]
  /** 서버가 계산한 상태. 아카이브, 대체됨, 유효 순으로 정한다. */
  state: DocumentState
  archived: boolean
  imported: boolean
  /** 대체하는 문서, 대체한 문서, 관련 문서의 이름. 다른 프로젝트 문서는 `PROJECT/이름`이다. */
  supersedes: string[]
  superseded_by: string[]
  related: string[]
  issues: string[]
  sha256: string
  size: number
  /** 단건 조회에만 붙는 원문 */
  content?: string
  created_at: string
  created_by: string
  updated_at: string
  updated_by: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
  /** q 검색일 때만 붙는다. 일치 부분은 [ ]로 감싼다. */
  snippet?: string
}

/** GET /v1/projects/{key}/records 목록 항목. 본문 없이 메타데이터와 세션 귀속 요약을 담는다. */
export interface RecordSummary {
  id: number
  project: string
  name: string
  kind: DocumentKind
  recorded_at: string | null
  title: string
  tags: string[]
  archived: boolean
  imported: boolean
  source_path: string | null
  sha256: string
  size_bytes: number
  created_at: string
  created_by: string
  updated_at: string
  updated_by: string
  created_session?: SessionSummary | null
  updated_session?: SessionSummary | null
}

export interface Page<T> {
  items: T[]
  total: number
  limit: number
  offset: number
}

export interface Section<T> {
  total: number
  items: T[]
}

export interface BoardColumn {
  status: IssueStatus
  total: number
  issues: IssueSummary[]
}

export interface Board {
  project: string | null
  columns: BoardColumn[]
}

export interface Overview {
  project: Project
  generated_at: string
  counts: {
    total: number
    open: number
    by_status: Record<IssueStatus, number>
    by_type: Record<IssueType, number>
    by_priority: Record<Priority, number>
  }
  doing: Section<DoingItem>
  review: Section<IssueSummary>
  blocked: Section<QueueItem>
  /** decision_needed가 있는 열린 이슈 */
  decisions: Section<DecisionItem>
  next: Section<QueueItem>
  /** 취소·삭제되지 않은 검증 필요(pending) 이슈. 최근 수정 순. */
  unverified: Section<IssueSummary>
  recent_activity: Section<Activity>
}

export interface AgendaProject {
  project: Project
  dormant: number
  user_turn: {
    review: Section<IssueSummary>
    decisions: Section<DecisionItem>
    unverified: Section<IssueSummary>
    tasks: Section<IssueSummary>
    waiting_sessions: Section<Session>
  }
  agent: {
    doing: Section<DoingItem>
    next: Section<QueueItem>
  }
  waiting: {
    blocked: Section<QueueItem>
    external: Section<IssueSummary>
  }
}

export interface Agenda {
  generated_at: string
  projects: AgendaProject[]
}

export interface LabelCount {
  label: string
  count: number
}

export interface Health {
  status: string
  version: string
  api_version: number
  milestone_target_dates?: boolean
}

export interface ErrorDetail {
  field?: string
  reason?: string
  message?: string
}

/** POST /v1/issues 본문 */
export interface IssueCreate {
  project: string
  title: string
  body?: string
  type?: IssueType
  status?: IssueStatus
  priority?: Priority
  labels?: string[]
  parent?: string | null
  depends_on?: string[]
  refs?: string[]
  recheck_condition?: string | null
  decision_needed?: string | null
  topic?: number | null
  milestone?: number | null
  verification_state?: VerificationState
  verification_note?: string | null
}

/** PATCH /v1/issues/{key} 본문(JSON Merge Patch). null은 지움이다. */
export interface IssuePatch {
  title?: string
  body?: string
  type?: IssueType
  status?: IssueStatus
  /** 상태를 바꿀 때만 쓴다. 취소·삭제로 바꿀 때는 필수다. */
  status_reason?: string
  topic?: number | null
  milestone?: number | null
  priority?: Priority
  labels?: string[]
  parent?: string | null
  depends_on?: string[]
  refs?: string[]
  recheck_condition?: string | null
  decision_needed?: string | null
  verification_state?: VerificationState
  verification_note?: string | null
}

export interface ProjectCreate {
  key: string
  name: string
}

export interface ProjectPatch {
  name?: string
  status?: ProjectStatus
}

export interface TopicCreate {
  name: string
  parent?: number | null
}

export interface TopicPatch {
  name?: string
  parent?: number | null
  status?: TopicStatus
}

/** POST /v1/projects/{key}/milestones 본문 */
export interface MilestoneCreate {
  name: string
  description?: string
  target_date?: string | null
}

/** PATCH /v1/milestones/{id} 본문(JSON Merge Patch). target_date의 null은 목표일을 지운다. */
export interface MilestonePatch {
  name?: string
  description?: string
  target_date?: string | null
  status?: MilestoneStatus
}

/** PATCH /v1/device-authorizations/{user_code} 본문. 대기 중인 요청만 바꿀 수 있다. */
export interface DeviceAuthorizationPatch {
  status: Exclude<DeviceAuthorizationStatus, 'pending'>
}

/** 통합 이벤트 스트림의 단건. 프로젝트가 없는 전역 이벤트는 project가 null이다. */
export interface EventItem {
  id: number
  at: string
  project: string | null
  kind: string
  subject: string
  actor: string
  session_id: string
  data: Record<string, unknown>
}

export interface EventListResponse {
  items: EventItem[]
  next_after: number
}

/** 작업 구간 Git 범위에 속한 단건 커밋 메타데이터. */
export interface WorkSpanGitCommit {
  id: number
  range_id: number
  seq: number
  sha: string
  subject: string
  files_changed: number
  committed_at?: string | null
}

/** 작업 구간 동안 한 저장소에서 만든 Git 커밋 범위. */
export interface WorkSpanGitRange {
  id: number
  span_id: number
  kind: SpanGitKind
  repo_id: string
  branch: string
  base_sha: string
  head_sha?: string | null
  integration_sha?: string | null
  commit_count: number
  recorded_at: string
  commits?: WorkSpanGitCommit[]
}

/** 한 세션이 이슈에서 작업한 구간과 Git 커밋 범위. */
export interface WorkSpan {
  id: number
  issue: string
  actor: string
  session_id: string
  user_id?: string | null
  client_host: string
  model?: string | null
  claim_id?: number | null
  parent_span_id?: number | null
  started_at: string
  ended_at: string | null
  outcome: SpanOutcome | null
  summary?: string | null
  active: boolean
  git_ranges?: WorkSpanGitRange[]
}

/** 에픽 소속 이슈의 작업 구간 롤업 항목. */
export interface EpicWorkSpan extends WorkSpan {
  issue_key: string
  issue_title: string
}

/** 커밋 SHA 접두사 역조회 결과의 단건 귀속 정보. */
export interface CommitAttribution {
  sha: string
  subject?: string
  files_changed?: number
  committed_at?: string | null
  matched_by: string
  repo_id: string
  branch: string
  kind: SpanGitKind
  range_id: number
  span_id: number
  issue: string
  epic_key?: string | null
  actor: string
  session_id: string
  user_id?: string | null
  client_host: string
  model?: string | null
  span_started_at: string
  span_ended_at?: string | null
  span_outcome?: SpanOutcome | null
}

/** GET /v1/commits/{sha} 응답. */
export interface CommitLookupResponse {
  sha: string
  items: CommitAttribution[]
  total: number
}

/** 메시지 확인(읽음) 기록. */
export interface MessageRead {
  message_id: number
  reader: string
  read_at: string
  read_by: string
  read_session: string
  read_host: string
  user_id?: string | null
}

/** 프로젝트 메시지 공간의 단건 메시지. 목록에서는 body, reads, replies가 생략된다. */
export interface Message {
  id: number
  project: string
  to: string | null
  to_session: SessionRef | null
  to_role: string | null
  issue: string | null
  reply_to: number | null
  reply_count: number
  title: string
  body?: string
  state: MessageState
  age: string
  created_at: string
  created_by: string
  created_session: string
  created_host: string
  user_id?: string | null
  expires_at: string
  deleted_at: string | null
  deleted_by: string | null
  deleted_session?: SessionSummary | null
  deleted_host?: string | null
  reads?: MessageRead[]
  replies?: Message[]
}

/** 현재 브라우저의 웹 인증 세션과 서버 인증 상태. */
export interface AuthSession {
  authenticated: boolean
  actor: string | null
  session_id: number | null
  expires_at: string | null
  has_passkey: boolean
  passkey_count: number
  local_mode: boolean
  auth_mode?: 'required' | 'none'
  needs_setup: boolean
  passkey_available: boolean
}

export type AuthLinkKind = 'setup' | 'invite' | 'login'

/** 발급된 1회용 개통·초대·로그인 링크. */
export interface AuthLinkCreated {
  id: number
  actor: string
  kind: AuthLinkKind
  code: string
  path: string
  expires_at: string
  created_by: string
}

/** 등록된 패스키의 공개 메타데이터 요약. */
export interface PasskeySummary {
  id: number
  actor: string
  credential_id: string
  name: string
  transports: string[]
  created_at: string
  last_used_at: string | null
}

export interface PasskeyCredentialDescriptor {
  type: 'public-key'
  id: string
  transports?: string[]
}

export interface PasskeyLoginOptions {
  challenge: string
  rpId?: string
  timeout?: number
  userVerification?: UserVerificationRequirement
  allowCredentials?: PasskeyCredentialDescriptor[]
}

export interface PasskeyBeginLoginResponse {
  challenge_id: string
  publicKey: PasskeyLoginOptions
}

export interface PasskeyLoginCredentialPayload {
  id: string
  rawId: string
  type: string
  response: {
    clientDataJSON: string
    authenticatorData: string
    signature: string
    userHandle?: string
  }
}

export interface PasskeyRegisterOptions {
  challenge: string
  rp: {
    id?: string
    name: string
  }
  user: {
    id: string
    name: string
    displayName: string
  }
  pubKeyCredParams: Array<{
    type: 'public-key'
    alg: number
  }>
  timeout?: number
  attestation?: AttestationConveyancePreference
  authenticatorSelection?: AuthenticatorSelectionCriteria
  excludeCredentials?: PasskeyCredentialDescriptor[]
}

export interface PasskeyBeginRegisterResponse {
  challenge_id: string
  publicKey: PasskeyRegisterOptions
}

export interface PasskeyRegisterCredentialPayload {
  id: string
  rawId: string
  type: string
  transports?: string[]
  response: {
    clientDataJSON: string
    attestationObject: string
  }
}
