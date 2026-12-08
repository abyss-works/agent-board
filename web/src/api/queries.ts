import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { BASE_URL, useApi } from '@/app/state'
import { milestoneListParams, normalizeMilestone } from '@/lib/milestones'
import {
  issueListQuery,
  type IssueListFilters,
  type MessageListParams,
  type RecordListParams,
  type SessionListParams,
  type WorkSpanListParams,
} from './client'
import type {
  Activity,
  ActorCreate,
  ActorPatch,
  ActorToken,
  ActorTokenFilter,
  Agenda,
  Board,
  CommitLookupResponse,
  DeviceAuthorization,
  DeviceAuthorizationPatch,
  EpicWorkSpan,
  Health,
  Issue,
  IssueCreate,
  IssuePatch,
  IssueSummary,
  LabelCount,
  Message,
  MessageRead,
  Milestone,
  MilestoneCreate,
  MilestonePatch,
  MilestoneStatus,
  Overview,
  Page,
  RecordDocument,
  Project,
  ProjectCreate,
  ProjectPatch,
  QueueItem,
  Session,
  Template,
  Topic,
  TopicCreate,
  TopicPatch,
  TopicStatus,
  WorkSpan,
} from './types'

/** 모든 질의 키는 이 값으로 시작한다. 쓰기 뒤 이 값으로 모든 조회를 다시 불러온다. */
export const QUERY_ROOT = 'agb'

/** 토큰 없이 조회한다. 로그인 화면에서는 연결 상태를 계속 갱신한다. */
export function useHealth(poll = false) {
  return useQuery({
    queryKey: [QUERY_ROOT, 'health'],
    queryFn: async ({ signal }): Promise<Health> => {
      const res = await fetch(`${BASE_URL}/v1/health`, { signal })
      if (!res.ok || !(res.headers.get('content-type') ?? '').includes('application/json')) throw new Error(`HTTP ${res.status}`)
      return await res.json()
    },
    refetchInterval: poll ? 5000 : false,
    retry: false,
  })
}

export function useProjects() {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'projects'],
    queryFn: ({ signal }) => api.get<Page<Project>>('/projects', { status: 'all', sort: 'key', limit: 200 }, signal),
  })
}

export function useOverview(projectKey: string | null) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'overview', projectKey],
    queryFn: ({ signal }) => api.get<Overview>(`/projects/${projectKey}/overview`, { limit: 50 }, signal),
    enabled: projectKey !== null,
  })
}

export function agendaQueryKey(projectKey: string | null) {
  return [QUERY_ROOT, 'agenda', projectKey] as const
}

/** 프로젝트 아젠다 조회(내 차례 대기 세션 포함). 프로젝트를 고르지 않으면 부르지 않는다. */
export function useAgenda(projectKey: string | null) {
  const api = useApi()
  return useQuery<Agenda>({
    queryKey: agendaQueryKey(projectKey),
    queryFn: ({ signal }) => api.getAgenda({ project: projectKey!, limit: 50 }, signal),
    enabled: projectKey !== null,
  })
}

export function useBoard(projectKey: string | null) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'board', projectKey],
    queryFn: ({ signal }) => api.get<Board>('/board', { project: projectKey, closed_days: 7, limit: 200 }, signal),
    placeholderData: keepPreviousData,
  })
}

export function useIssues(filters: IssueListFilters) {
  const api = useApi()
  const query = issueListQuery(filters)
  return useQuery({
    queryKey: [QUERY_ROOT, 'issues', query],
    queryFn: ({ signal }) => api.get<Page<IssueSummary>>(`/issues${query}`, undefined, signal),
    placeholderData: keepPreviousData,
  })
}

export function useIssue(key: string) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'issue', key],
    queryFn: ({ signal }) => api.get<Issue>(`/issues/${key}`, undefined, signal),
  })
}

export function useIssueActivity(key: string) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'issue-activity', key],
    queryFn: ({ signal }) => api.get<Page<Activity>>(`/issues/${key}/activity`, { limit: 200 }, signal),
  })
}

export function issueSpansQueryKey(key: string, params?: WorkSpanListParams) {
  return [QUERY_ROOT, 'issue-spans', key, params?.limit ?? null, params?.offset ?? null] as const
}

/** 이슈 소속 작업 구간과 Git 커밋 타임라인 조회. */
export function useIssueSpans(key: string, params?: WorkSpanListParams, options?: { enabled?: boolean }) {
  const api = useApi()
  return useQuery<Page<WorkSpan>>({
    queryKey: issueSpansQueryKey(key, params),
    queryFn: ({ signal }) => api.listIssueSpans(key, params, signal),
    enabled: key !== '' && (options?.enabled ?? true),
  })
}

export function epicSpansQueryKey(key: string, params?: WorkSpanListParams) {
  return [QUERY_ROOT, 'epic-spans', key, params?.limit ?? null, params?.offset ?? null] as const
}

/** 에픽 소속 이슈의 작업 구간 롤업 타임라인 조회. */
export function useEpicSpans(key: string, params?: WorkSpanListParams, options?: { enabled?: boolean }) {
  const api = useApi()
  return useQuery<Page<EpicWorkSpan>>({
    queryKey: epicSpansQueryKey(key, params),
    queryFn: ({ signal }) => api.listEpicSpans(key, params, signal),
    enabled: key !== '' && (options?.enabled ?? true),
  })
}

export function sessionSpansQueryKey(actor: string | null, sessionId: string | null, params?: WorkSpanListParams) {
  return [QUERY_ROOT, 'session-spans', actor, sessionId, params?.limit ?? null, params?.offset ?? null] as const
}

/** 세션별 작업 구간 목록 조회. */
export function useSessionSpans(
  actor: string | null,
  sessionId: string | null,
  params?: WorkSpanListParams,
  options?: { enabled?: boolean },
) {
  const api = useApi()
  return useQuery<Page<WorkSpan>>({
    queryKey: sessionSpansQueryKey(actor, sessionId, params),
    queryFn: ({ signal }) => api.listSessionSpans(actor!, sessionId!, params, signal),
    enabled: actor !== null && sessionId !== null && (options?.enabled ?? true),
  })
}

const COMMIT_SHA_RE = /^[0-9a-f]{7,40}$/

export function commitLookupQueryKey(sha: string | null, repo?: string | null) {
  return [QUERY_ROOT, 'commit-lookup', sha?.trim().toLowerCase() || null, repo?.trim() || null] as const
}

/** 커밋 SHA 접두사(7~40자 16진수) 역조회. */
export function useCommitLookup(sha: string | null, repo?: string | null, options?: { enabled?: boolean }) {
  const api = useApi()
  const normalizedSha = sha?.trim().toLowerCase() ?? ''
  const normalizedRepo = repo?.trim() || null
  return useQuery<CommitLookupResponse>({
    queryKey: commitLookupQueryKey(normalizedSha || null, normalizedRepo),
    queryFn: ({ signal }) => api.lookupCommit(normalizedSha, normalizedRepo ? { repo: normalizedRepo } : undefined, signal),
    enabled: COMMIT_SHA_RE.test(normalizedSha) && (options?.enabled ?? true),
  })
}

export function messagesQueryKey(project: string | null, params?: MessageListParams) {
  return [
    QUERY_ROOT,
    'messages',
    project,
    params?.to?.trim() || null,
    params?.to_role?.trim() || null,
    params?.unread_by?.trim() || null,
    params?.issue?.trim() || null,
    params?.all ?? null,
    params?.limit ?? null,
    params?.offset ?? null,
  ] as const
}

/** 프로젝트 메시지 목록 조회. 프로젝트를 고르지 않으면 부르지 않는다. */
export function useMessages(project: string | null, params?: MessageListParams) {
  const api = useApi()
  return useQuery<Page<Message>>({
    queryKey: messagesQueryKey(project, params),
    queryFn: ({ signal }) => api.listMessages(project!, params, signal),
    placeholderData: keepPreviousData,
    enabled: project !== null,
  })
}

export function messageQueryKey(id: number | null) {
  return [QUERY_ROOT, 'message', id] as const
}

/** 메시지 단건 조회(본문·읽음 목록·답글 포함). */
export function useMessage(id: number | null) {
  const api = useApi()
  return useQuery<Message>({
    queryKey: messageQueryKey(id),
    queryFn: ({ signal }) => api.getMessage(id!, signal),
    enabled: id !== null,
  })
}

/** 메시지 확인 표시. 성공 시 전체 조회 캐시를 무효화한다. */
export function useAckMessage() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation<MessageRead, unknown, { id: number; reader: string }>({
    mutationFn: ({ id, reader }) => api.ackMessage(id, reader),
    onSuccess: () => invalidate(),
  })
}

export interface ActivityFilters {
  project: string | null
  actor: string | null
  kind: string | null
  /** 세션 ID 필터. 서버 GET /v1/activity의 session 질의로 보낸다. */
  session?: string | null
  limit?: number
}

export function activityQueryKey(f: ActivityFilters) {
  return [QUERY_ROOT, 'activity', f.project, f.actor, f.kind, f.session ?? null, f.limit ?? 100] as const
}

export function useActivity(f: ActivityFilters, options?: { enabled?: boolean }) {
  const api = useApi()
  const session = f.session ?? null
  const limit = f.limit ?? 100
  return useQuery({
    queryKey: activityQueryKey(f),
    queryFn: ({ signal }) =>
      api.get<Page<Activity>>('/activity', { project: f.project, actor: f.actor, kind: f.kind, session, limit }, signal),
    placeholderData: keepPreviousData,
    enabled: options?.enabled ?? true,
  })
}

export function sessionsQueryKey(params?: SessionListParams) {
  return [
    QUERY_ROOT,
    'sessions',
    params?.project ?? null,
    params?.actor ?? null,
    params?.parent ?? null,
    params?.active ?? null,
    params?.named ?? null,
    params?.waiting ?? null,
    params?.limit ?? null,
    params?.offset ?? null,
  ] as const
}

/** 세션 목록 조회. 기본 갱신 정책을 상속한다. */
export function useSessions(params?: SessionListParams, options?: { enabled?: boolean }) {
  const api = useApi()
  return useQuery<Page<Session>>({
    queryKey: sessionsQueryKey(params),
    queryFn: ({ signal }) => api.listSessions(params, signal),
    placeholderData: keepPreviousData,
    enabled: options?.enabled ?? true,
  })
}

export function sessionQueryKey(actor: string | null, sessionId: string | null) {
  return [QUERY_ROOT, 'session', actor, sessionId] as const
}

/** 세션 단건 조회(자식 세션 포함). 행위자와 세션 ID가 모두 있을 때만 호출한다. */
export function useSession(actor: string | null, sessionId: string | null) {
  const api = useApi()
  return useQuery<Session>({
    queryKey: sessionQueryKey(actor, sessionId),
    queryFn: ({ signal }) => api.getSession(actor!, sessionId!, signal),
    enabled: actor !== null && sessionId !== null,
  })
}

export interface DocumentFilters {
  project: string | null
  q: string
  kind: readonly string[]
  /** 비어 있으면 서버 기본인 유효 문서만 찾는다. */
  state: readonly string[]
}

/** GET /v1/documents. q가 있으면 관련도 순이고 스니펫이 붙는다. 없으면 날짜 최신 먼저다. 종류·상태는 쉼표 OR. */
export function useDocuments(f: DocumentFilters, options?: { enabled?: boolean }) {
  const api = useApi()
  const params = { project: f.project, q: f.q, kind: f.kind.join(','), state: f.state.join(','), limit: 200 }
  return useQuery({
    queryKey: [QUERY_ROOT, 'documents', params],
    queryFn: ({ signal }) => api.get<Page<RecordDocument>>('/documents', params, signal),
    placeholderData: keepPreviousData,
    enabled: options?.enabled ?? true,
  })
}

export function recordsQueryKey(project: string | null, params?: RecordListParams) {
  return [
    QUERY_ROOT,
    'records',
    project,
    Array.isArray(params?.kind) ? params.kind.join(',') : (params?.kind ?? null),
    params?.session?.trim() || null,
    params?.include_archived ?? null,
    params?.limit ?? null,
    params?.offset ?? null,
  ] as const
}

/** GET /v1/projects/{key}/records. 세션 필터(?session=)를 지원한다. */
export function useRecords(project: string | null, params?: RecordListParams, options?: { enabled?: boolean }) {
  const api = useApi()
  return useQuery({
    queryKey: recordsQueryKey(project, params),
    queryFn: ({ signal }) => api.listRecords(project!, params, signal),
    placeholderData: keepPreviousData,
    enabled: project !== null && (options?.enabled ?? true),
  })
}

export function useDocument(projectKey: string, name: string) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'document', projectKey, name],
    queryFn: ({ signal }) => api.get<RecordDocument>(`/projects/${projectKey}/documents/${encodeURIComponent(name)}`, undefined, signal),
  })
}

export function useQueue(projectKey: string | null, status: string, limit: number) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'queue', projectKey, status, limit],
    queryFn: ({ signal }) => api.get<Page<QueueItem>>('/queue', { project: projectKey, status, limit }, signal),
  })
}

export function useLabels(projectKey: string | null) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'labels', projectKey],
    queryFn: ({ signal }) => api.get<{ items: LabelCount[] }>('/labels', { project: projectKey }, signal),
  })
}

/** 프로젝트의 주제 목록. 대주제 이름순, 그 아래 주제 이름순이다. 프로젝트를 고르지 않으면 부르지 않는다. */
export function useTopics(projectKey: string | null, status: TopicStatus | 'all' = 'active') {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'topics', projectKey, status],
    queryFn: ({ signal }) => api.get<{ items: Topic[] }>(`/projects/${projectKey}/topics`, { status: status === 'active' ? undefined : status }, signal),
    enabled: projectKey !== null,
  })
}

const OPEN_ONLY: readonly MilestoneStatus[] = ['open']

/**
 * 프로젝트의 마일스톤 목록. 기본은 열린 것만이고, 서버가 목표일 순(목표일이 없는 것은 뒤)으로 돌려준다.
 * 프로젝트를 고르지 않으면 부르지 않는다.
 */
export function useMilestones(projectKey: string | null, statuses: readonly MilestoneStatus[] = OPEN_ONLY) {
  const api = useApi()
  const params = milestoneListParams(statuses)
  return useQuery({
    queryKey: [QUERY_ROOT, 'milestones', projectKey, params.status ?? 'open'],
    queryFn: ({ signal }) => api.get<{ items: Milestone[] }>(`/projects/${projectKey}/milestones`, params, signal),
    select: (data) => ({ ...data, items: data.items.map(normalizeMilestone) }),
    enabled: projectKey !== null,
  })
}

/** 이슈 종류별 본문 템플릿. 자주 바뀌지 않으므로 주기적 갱신에서 뺀다. */
export function useTemplates() {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'templates'],
    queryFn: ({ signal }) => api.get<{ items: Template[] }>('/templates', undefined, signal),
    refetchInterval: false,
    staleTime: 5 * 60_000,
  })
}

export const ACTORS_QUERY_PREFIX = [QUERY_ROOT, 'actors'] as const

export function actorsQueryKey(includeInactive = false) {
  return includeInactive ? ([QUERY_ROOT, 'actors', 'all'] as const) : ([QUERY_ROOT, 'actors'] as const)
}

export function useActors(includeInactive = false) {
  const api = useApi()
  return useQuery({
    queryKey: actorsQueryKey(includeInactive),
    queryFn: ({ signal }) => api.listActors(includeInactive ? { include_inactive: true } : undefined, signal),
    refetchInterval: false,
    staleTime: 60_000,
  })
}

export function useCreateActor() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: ActorCreate) => api.createActor(body),
    onSuccess: () => qc.invalidateQueries({ queryKey: ACTORS_QUERY_PREFIX }),
  })
}

export function usePatchActor() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, active }: { id: string } & ActorPatch) => api.patchActor(id, { active }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ACTORS_QUERY_PREFIX }),
  })
}

/** 기기 승인 단건 조회 쿼리 키 앞부분. 재연결 일괄 무효화에서 제외할 때 쓴다. */
export const DEVICE_AUTHORIZATION_KEY = [QUERY_ROOT, 'device-authorization'] as const

export function deviceAuthorizationKey(userCode: string | null) {
  return [...DEVICE_AUTHORIZATION_KEY, userCode] as const
}

/**
 * 기기 승인 요청 한 건. 정규화한 코드(`XXXX-XXXX`)로 조회하고, 코드가 없으면 부르지 않는다.
 * 요청은 CLI가 토큰을 받아 가면 서버에서 지워지므로 주기적 갱신과 창 포커스 갱신에서 뺀다.
 * 승인·거부한 뒤 화면의 결과가 사라지지 않게 하려는 것이다.
 */
export function useDeviceAuthorization(userCode: string | null) {
  const api = useApi()
  return useQuery({
    queryKey: deviceAuthorizationKey(userCode),
    queryFn: ({ signal }) => api.get<DeviceAuthorization>(`/device-authorizations/${userCode}`, undefined, signal),
    enabled: userCode !== null,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}

/** 발급한 행위자 토큰 목록. 서버가 id 내림차순으로 돌려준다. */
export function useActorTokens(status: ActorTokenFilter) {
  const api = useApi()
  return useQuery({
    queryKey: [QUERY_ROOT, 'tokens', status],
    queryFn: ({ signal }) => api.get<{ items: ActorToken[] }>('/tokens', { status }, signal),
  })
}

function useInvalidateAll() {
  const qc = useQueryClient()
  return () => qc.invalidateQueries({ queryKey: [QUERY_ROOT] })
}

export function useCreateIssue() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (body: IssueCreate) => api.post<Issue>('/issues', body),
    onSuccess: () => invalidate(),
  })
}

export interface PatchIssueInput {
  key: string
  patch: IssuePatch
  /** 현재 version. If-Match로 보내 다른 곳의 변경을 덮어쓰지 않는다. */
  version: number
}

export function usePatchIssue() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, patch, version }: PatchIssueInput) => api.patch<Issue>(`/issues/${key}`, patch, { ifMatch: version }),
    onSuccess: (issue) => {
      qc.setQueryData([QUERY_ROOT, 'issue', issue.key], issue)
    },
    onSettled: () => qc.invalidateQueries({ queryKey: [QUERY_ROOT] }),
  })
}

export function useDeleteIssue() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ key, version, reason }: { key: string; version: number; reason: string }) =>
      api.delete<Issue>(`/issues/${key}`, { ifMatch: version, query: { reason } }),
    onSettled: () => invalidate(),
  })
}

/** 검증 필요(pending) 이슈를 검증 완료(verified)로 표시한다. */
export function useVerifyIssue() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, version }: { key: string; version?: number }) => api.verifyIssue(key, version),
    onSuccess: (issue) => {
      qc.setQueryData([QUERY_ROOT, 'issue', issue.key], issue)
    },
    onSettled: () => qc.invalidateQueries({ queryKey: [QUERY_ROOT] }),
  })
}

/** 검증 완료(verified) 이슈를 다시 검증 필요(pending)로 되돌린다. */
export function useUnverifyIssue() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, version }: { key: string; version?: number }) => api.unverifyIssue(key, version),
    onSuccess: (issue) => {
      qc.setQueryData([QUERY_ROOT, 'issue', issue.key], issue)
    },
    onSettled: () => qc.invalidateQueries({ queryKey: [QUERY_ROOT] }),
  })
}

export interface VerifyManyResult {
  done: number
  failed: number
  /** 처음 실패한 요청의 오류 */
  firstError: unknown
}

/** 키마다 검증 완료 요청을 차례로 보낸다. 일부가 실패해도 나머지는 계속한다. */
export function useVerifyMany() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: async (keys: string[]): Promise<VerifyManyResult> => {
      const result: VerifyManyResult = { done: 0, failed: 0, firstError: undefined }
      for (const key of keys) {
        try {
          await api.verifyIssue(key)
          result.done += 1
        } catch (err) {
          result.failed += 1
          result.firstError ??= err
        }
      }
      return result
    },
    onSettled: () => invalidate(),
  })
}

export function useCreateComment() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ key, body }: { key: string; body: string }) => api.post<Activity>(`/issues/${key}/comments`, { body }),
    onSuccess: () => invalidate(),
  })
}

export function useCreateTopic() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ project, body }: { project: string; body: TopicCreate }) => api.post<Topic>(`/projects/${project}/topics`, body),
    onSuccess: () => invalidate(),
  })
}

export function usePatchTopic() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ id, patch }: { id: number; patch: TopicPatch }) => api.patch<Topic>(`/topics/${id}`, patch),
    onSuccess: () => invalidate(),
  })
}

export function useDeleteTopic() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (id: number) => api.delete<Topic>(`/topics/${id}`),
    onSuccess: () => invalidate(),
  })
}

export function useCreateMilestone() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ project, body }: { project: string; body: MilestoneCreate }) => api.post<Milestone>(`/projects/${project}/milestones`, body),
    onSuccess: () => invalidate(),
  })
}

export function usePatchMilestone() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ id, patch }: { id: number; patch: MilestonePatch }) => api.patch<Milestone>(`/milestones/${id}`, patch),
    onSuccess: () => invalidate(),
  })
}

export function useDeleteMilestone() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (id: number) => api.delete<Milestone>(`/milestones/${id}`),
    onSuccess: () => invalidate(),
  })
}

export function useCreateProject() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (body: ProjectCreate) => api.post<Project>('/projects', body),
    onSuccess: () => invalidate(),
  })
}

export function usePatchProject() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: ({ key, patch }: { key: string; patch: ProjectPatch }) => api.patch<Project>(`/projects/${key}`, patch),
    onSuccess: () => invalidate(),
  })
}

export function useDeleteProject() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (key: string) => api.delete<Project>(`/projects/${key}`),
    onSuccess: () => invalidate(),
  })
}

/** 대기 중인 기기 승인 요청을 승인하거나 거부한다. 응답을 조회 결과로 바로 쓴다. 다시 불러오면 CLI가 토큰을 받아 간 뒤에는 요청이 없어 결과가 사라진다. */
export function useDecideDeviceAuthorization() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    meta: { ignoreActorRejected: true },
    mutationFn: ({ userCode, status }: { userCode: string; status: DeviceAuthorizationPatch['status'] }) =>
      api.patch<DeviceAuthorization>(`/device-authorizations/${userCode}`, { status }),
    onSuccess: (auth, { userCode }) => {
      qc.setQueryData(deviceAuthorizationKey(userCode), auth)
      if (auth.status === 'approved') {
        void qc.invalidateQueries({ queryKey: ACTORS_QUERY_PREFIX })
      }
    },
  })
}

/** 활성 토큰 하나를 폐기한다. 폐기한 뒤 이 인스턴스의 조회를 다시 불러온다. */
export function useRevokeActorToken() {
  const api = useApi()
  const invalidate = useInvalidateAll()
  return useMutation({
    mutationFn: (id: number) => api.delete<ActorToken>(`/tokens/${id}`),
    onSuccess: () => invalidate(),
  })
}

export const PASSKEYS_QUERY_KEY = [QUERY_ROOT, 'passkeys'] as const

/** 현재 로그인한 사용자의 등록된 패스키 목록을 조회한다. */
export function usePasskeys() {
  const api = useApi()
  return useQuery({
    queryKey: PASSKEYS_QUERY_KEY,
    queryFn: ({ signal }) => api.listPasskeys(signal),
  })
}

/** 등록된 패스키를 삭제하고 패스키 목록 캐시를 무효화한다. */
export function useDeletePasskey() {
  const api = useApi()
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: number) => api.deletePasskey(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: PASSKEYS_QUERY_KEY }),
  })
}

/** 새 기기 진입 또는 다른 사용자 초대를 위한 1회용 로그인 링크를 발급한다. */
export function useCreateAuthLink() {
  const api = useApi()
  return useMutation({
    mutationFn: (body?: { actor?: string; ttl_seconds?: number }) => api.createAuthLink(body),
  })
}
