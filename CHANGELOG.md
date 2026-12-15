# 변경 기록

버전마다 바뀐 점을 적는다. 버전은 `vX.Y.Z` 형식이며 `main` 브랜치의 병합 커밋 이름과 같다.

## v0.20.0 (2026-12-15)

### 서버와 API

- 개인 지식 베이스 스코프(`personal`)를 도입한다(마이그레이션 `0007_personal_scope.sql`).
  - `personal`은 예약된 프로젝트 키 별칭으로, 프로젝트 관리 경로(`/v1/projects`)의 생성·수정·삭제는 `422 personal_scope_protected`로 거절하고 기본 프로젝트 목록과 미지정 검색에서 격리한다.
  - `personal` 스코프 요청에는 명시적 `X-User` 헤더가 필수이며(미지정 시 `422`), 첫 쓰기 시 사용자별 결정적 내부 키(`U` + 9자 해시)로 개인 프로젝트를 지연 생성(lazy provisioning)한다.
  - 동적 작업 트래커(`issues`, `epics`, `milestones`, `messages`)에 대한 `personal` 쓰기는 `422 project_scope_required`로 차단하고, `spec`, `record`, 호환 `documents`, 그래프 간선(`GET /v1/edges/candidates`, `POST /v1/edges`)만 허용한다.
  - `POST /v1/context/query`에 `include_personal`(기본 `false`) 옵션을 추가해 명시적 `X-User`와 함께 요청할 때만 개인 지식 베이스를 검색에 포함한다.
- Windows 환경에서 `agb migrate --source`의 읽기 전용 SQLite URI 생성 시 드라이브 경로 앞에 `/`를 붙여 `file:///C:/...` 형식으로 올바르게 열도록 수정한다.

### CLI와 MCP

- `context`, `spec`, `record`, `doc`(`put`, `list`, `search`, `get`, `archive`, `unarchive`, `link`, `unlink`, `activity`), `edge`(`candidates`, `add`) 명령에서 `personal` 스코프 및 `--include-personal` 지정 시 `--user`/`AGB_USER` 누락을 사용법 오류(종료 코드 2)로 선차단한다.
- MCP 도구(`agb_context`, `agb_spec_put`, `agb_record_add`, `agb_record_list`)에 호출별 `user` 인자와 `include_personal` 옵션을 추가한다.

## v0.19.1 (2026-12-09)

### 서버와 API

- `agb doc archive` 실행 시 `rag_chunk.archived`를 원자적으로 동기화하고, 기존 아카이브 문서의 청크 상태를 일괄 보정하는 PostgreSQL 마이그레이션(`0006`)을 추가한다.
- `agb doc get`의 `superseded_by` 해석을 `WITH RECURSIVE` 기반 다중 홉 추적으로 확장하고 `spec` 문서 대체 간선(`supersedes`)을 함께 지원한다.
- `agb record add` 시 본문 YAML 프런트매터의 `supersedes`, `related`, `issue`, `issues` 참조를 그래프 간선으로 자동 등록한다.

### CLI

- 기록 문서 보관·복원 명령 `agb record archive`·`agb record unarchive`와 교차 타입 노드 키를 해석해 간선을 추가하는 `agb edge add` 명령을 추가한다.

## v0.19.0 (2026-12-08)

### 운영자 확인 사항

- `AGB_AUTH_MODE`(`required` | `none`) 환경변수를 도입한다. 운영·외부 공개 서버는 기본값 `required`로 외부 인증 경계를 유지하고, 로컬 Docker Compose(`compose.yaml`)나 사설망 환경에서는 명시적 무인증 모드(`AGB_AUTH_MODE=none`)로 로그인·개통 링크·토큰 없이 즉시 진입할 수 있다. `agb serve --local`은 루프백 시드 토큰(`local-auth.json`)과 웹 자동 진입을 사용한다. 루트 `compose.yaml`의 기본 바인딩을 `127.0.0.1`로 좁히며, 외부에 공개할 때는 `AGB_AUTH_MODE=required`로 전환한다.
- 에이전트 인증을 단일 토큰 공유와 파라미터 기반 명의 분리로 단순화한다. 토큰-행위자 일치 강제(`403 actor_mismatch`), 미등록 행위자 사전 등록 강제(`422 actor_not_registered`), 관리 경로 `userOnly` 제한(`403 user_only`), `user` 행위자의 기기 승인 요청 제한을 제거한다. 명시적으로 비활성화한 행위자의 `403 actor_inactive` 차단은 그대로 유지한다.

### 배포

- 루트 `compose.yaml`에 `AGB_AUTH_MODE=${AGB_AUTH_MODE:-none}`과 루프백 기본 바인딩(`127.0.0.1`)을 적용해 별도 로그인·개통 링크 없이 로컬 기동 직후 웹과 CLI로 바로 진입할 수 있게 한다.

### 서버와 API

- `AGB_AUTH_MODE=none|required` 설정을 더한다. `none` 모드에서는 인증 헤더나 세션 쿠키 없이도 요청을 허용하며, `GET /v1/auth/session` 응답에 `auth_mode`를 포함한다.
- 인증을 통과한 단일 토큰(공용 토큰 또는 발급 토큰)으로 여러 `X-Actor` 명의를 공유해 호출할 수 있으며, 유효한 형식(`^[a-z0-9]{1,32}$`)의 미등록 행위자 ID는 첫 요청 시 `kind=agent`, `active=true`로 자동 등록한다.
- 관리 경로(`POST /v1/actors`, `PATCH /v1/actors/{id}`, `GET /v1/tokens`, `DELETE /v1/tokens/{id}`, `GET`/`PATCH /v1/device-authorizations/{user_code}`)의 `userOnly` 제한을 제거하고, `user` 행위자도 기기 승인 요청을 만들 수 있게 한다.
- 직접 토큰 발급 경로 `POST /v1/auth/tokens`와 선택적 사용자 귀속 헤더 `X-User`를 더한다.

### CLI와 MCP

- 직접 토큰 발급 명령 `agb auth token`을 더한다.
- `--actor` 생략 시 기본 행위자를 `owner`로 전환하고, 전역 사용자 귀속 옵션 `--user`(`AGB_USER`)를 더한다.
- `AGB_AUTH_MODE=none` 서버에 토큰 없이 요청할 수 있도록 빈 토큰 시 `Authorization` 헤더를 생략하고, 인증이 필요한 서버에서는 단일·공유 토큰 하나로 `--actor`/`X-Actor`만 달리 주어 여러 에이전트 명의를 분리 기록할 수 있게 한다.

### 웹

- `AuthSession` 타입에 `auth_mode`를 추가하고, `auth_mode=none` 또는 `local_mode`인 무인증 모드에서 사이드바의 패스키 등록 유도 링크·로그아웃 버튼과 `/actors` 화면의 패스키 미등록 경고 배지를 숨긴다.

### 스킬과 문서

- `README.md`, `deploy/README.md`, 내장 스킬 `tool-agb`(`SKILL.md`, `references/setup.md`)에서 에이전트별 개별 로그인·사전 등록 필수 안내를 `AGB_AUTH_MODE`, 단일 토큰 공유, `agb auth token`, 파라미터 기반 명의 분리와 자동 등록 설명으로 정렬한다.

## v0.18.0 (2026-12-08)

### 운영자 확인 사항

- 서버가 시작할 때 PostgreSQL은 `schema_migrations` 2에서 3(`0003_session_attribution_and_actor_registry.sql`), 4(`0004_work_span_and_git_attribution.sql`), 5(`0005_web_auth.sql`)로, SQLite는 `user_version` 26에서 27(`0027_web_auth.sql`)로 자동 이관한다. SQLite와 달리 `v0.17.0`의 PostgreSQL 마이그레이터는 내장 마이그레이션(`0001`, `0002`) 적용 여부만 확인하고 상위 스키마(3~5)에서 구 바이너리 기동을 차단하지 않는다. 태그만 `v0.17.0`으로 되돌리면 구 바이너리가 그대로 기동해 비활성 행위자 차단 우회, 세션 외래 키 누락, 작업 구간 미동기화, 웹 세션 인증 불가 같은 정합성 훼손이 발생한다. 업그레이드 직전에 `pg_dump` 백업을 확보하고, 롤백 시에는 백업 복원과 함께 이전 태그를 적용한다.
- 호환 단절: 기기 승인(`PATCH /v1/device-authorizations/{user_code}`) 시 미등록 `agent` 행위자 자동 등록을 제거한다. 미등록 행위자 요청과 기기 로그인 시작은 `422 validation_failed`(`actor_not_registered`)로, 비활성 행위자는 `403 forbidden`(`actor_inactive`)으로 거절한다. 새 행위자는 사용자 권한으로 `POST /v1/actors`(`agb actor create <id> --kind agent|user` 또는 웹 `/actors`)에 먼저 등록한다.
- `AGB_TOKEN`(지정 시 32자 이상 유지)과 `AGB_ACTORS`(생략 시 `owner:user,claude:agent,codex:agent,gemini:agent`와 기본 `system` 행위자)를 선택 설정으로 바꾼다. 운영 Compose(`deploy/compose.pg.prod.yaml`)는 명시적 환경변수 검증을 유지하며 루트 `compose.yaml`은 사전 토큰 생성 없이 바로 기동한다. 등록된 패스키와 활성 웹 세션이 없는 원격 서버가 처음 기동할 때는 24시간 유효한 1회용 개통 링크(`/?login=agbl_...`)를 표준 오류 로그에 출력한다.
- `.github/workflows/deploy.yml`의 `deploy` 잡 러너 라벨을 `[self-hosted, agb-deploy]`로 통일한다.

### 배포

- GHCR 배포 이미지(`git-<커밋 7자>`, `git-<커밋 7자>-pg`, `main`)를 네이티브 `amd64`와 `arm64` 러너에서 병렬 빌드해 `linux/amd64`와 `linux/arm64` 멀티아키텍처 매니페스트로 동시 발행하고, `Dockerfile`의 빌드 스테이지에 `BUILDPLATFORM`과 `TARGETOS`/`TARGETARCH` 교차 빌드를 적용한다.
- `.github/workflows/deploy.yml`의 `deploy` 잡 러너 라벨을 `[self-hosted, agb-deploy]`로 변경한다.
- `deploy/README.md`의 호스트 Compose 배포 조건과 이미지 태그 안내를 정리한다.
- 루트 `compose.yaml`이 별도 환경 파일이나 `AGB_TOKEN` 생성 없이 기본 설정으로 기동하도록 바꾼다.

### 서버와 API

- 행위자 레지스트리와 전 자원 세션 귀속을 더한다.
  - `POST /v1/actors`, `PATCH /v1/actors/{id}`, `GET /v1/actors?include_inactive=true`를 더한다. `system`과 자기 자신의 비활성화는 `409 protected`로 막고, 행위자를 비활성화하면 열린 SSE 스트림과 웹 세션을 즉시 종료하며 대기 중인 기기 승인 토큰 교환을 차단한다.
  - 세션 대리키(`session.id`)와 사용자 귀속(`user_id`)을 도입한다. 상태 자원(`project`, `epic`, `milestone`, `spec_document`, `record_document`, `issue`, `graph_edge`)과 `message.deleted_session` 조회 응답에는 `SessionSummary`를 포함하고, 이력·협업 자원에는 `session_pk`와 `user_id` 등 시점 불변 귀속 필드를 기록한다. `GET /v1/projects/{key}/records?session=` 필터와 `agb migrate`의 시드 행위자 호환, 세션 귀속 백필을 더한다.
  - 이슈 상태 전이 시 점유 자동 동기화, 댓글 작성 시 이슈 갱신 정보 동기화, 30분(대기 상태 24시간) 유예 생존 판정을 복구한다.
- 작업 구간(`work_span`, `work_span_git_range`, `work_span_git_commit`)과 단방향 Git 커밋 매핑을 더한다.
  - `X-Model` 선택 헤더 검증, `issue_claim`과 연동되는 작업 구간 자동 시작·종료, `span.started`, `span.ended`, `span.git_recorded` SSE 이벤트를 더한다.
  - HTTP API 8종(`GET`/`POST /v1/issues/{key}/spans`, `GET`/`PATCH /v1/spans/{id}`, `POST /v1/spans/{id}/git`, `GET /v1/epics/{key}/spans`, `GET /v1/sessions/{actor}/{session}/spans`, `GET /v1/commits/{sha}?repo=`)을 더한다. SQLite 모드에서는 `501 not_implemented`를 돌려준다.
- 외부 의존 없는 내장 웹 인증을 더한다.
  - Go 표준 라이브러리 기반 WebAuthn 검증(`ES256`, `RS256`, `EdDSA`), `agbl_` 1회용 개통, 로그인, 초대 링크, 90일 자동 연장 `HttpOnly` 세션 쿠키(`agb_session`), `--local` 루프백 자동 로그인(`POST /v1/auth/local`)을 더한다.
  - 공개·보호 `/v1/auth/*` 12개 엔드포인트(`GET /v1/auth/session`, `POST /v1/auth/local`, `POST /v1/auth/links/consume`, `POST /v1/auth/passkey/login/begin`, `POST /v1/auth/passkey/login/finish`, `POST /v1/auth/logout`, `POST /v1/auth/session/upgrade`, `POST /v1/auth/links`, `GET /v1/auth/passkeys`, `POST /v1/auth/passkey/register/begin`, `POST /v1/auth/passkey/register/finish`, `DELETE /v1/auth/passkeys/{id}`)를 더한다.
  - `Origin`, `Sec-Fetch-Site`, `X-Client-Host` 기반 CSRF 검증, 액세스 로그의 `?login=` 값 마스킹, `Referrer-Policy: no-referrer` 응답 헤더를 적용한다.

### CLI와 MCP

- `agb actor list`, `create`, `enable`, `disable` 명령을 더하고 미등록·비활성 행위자 오류 시 등록·활성화 안내를 출력한다.
- 전 명령의 출력에 세션 귀속 정보를 표시하고 `record list`와 `doc list`에 `--session` 필터를 더한다.
- `agb span` 하위 명령과 `agb commit show`를 더한다. 다중 Git 저장소의 커밋 범위를 자동으로 수집해 작업 구간에 기록한다.
- MCP 도구에 3단 `session_id` 해석(`session_id` 인자, `_meta.session_id`, 기본 세션 순)을 적용하고 `agb_record_list`, `agb_span_start`, `agb_span_end`, `agb_span_list` 도구를 더한다.
- 웹 진입 명령 `agb web`과 1회용 링크 발급 명령 `agb auth link`를 더하고, 최상위 도움말을 표준 명령 중심으로 재편한다.

### 웹

- 전 화면에 `SessionBadge` 세션 귀속 표시를 더하고, `/actors` 화면에 행위자 활성 관리, 패스키 등록·삭제, 초대 링크 발급 기능을 더한다.
- 이슈, 에픽, 세션 상세 화면에 작업 구간과 Git 커밋 타임라인을 더한다.
- 메시지 공간(`/messages`)과 Git 커밋 역조회(`/commits`) 화면을 더한다. `/milestones`를 `/stages`로 통합하고 폐기된 주제 관리 UI를 제거한다.
- `LoginPage`에서 수동 공용 토큰 입력을 제거하고 패스키, 1회용 링크, 로컬 자동 진입 흐름으로 바꾼다. 기존 `localStorage` 토큰은 1회 쿠키 세션으로 승격한 뒤 삭제한다.
- `/commits` 화면에서 대문자나 공백이 포함된 SHA 입력을 소문자로 정규화해 조회한다.
- SSE 실시간 캐시 무효화 대상에 `message.*`, `epic.*` 이벤트와 `stage-milestones`, 에픽 쿼리 갱신을 더한다.

### 스킬과 문서

- 내장 스킬 `tool-agb`와 `README.md`에 행위자 레지스트리, 작업 구간과 커밋 조회, 표준 CLI와 MCP 접점, 내장 웹 인증(`agb web`, `agb auth link`) 안내를 더한다.

## v0.17.0 (2026-12-01)

### 운영자 확인 사항

- PostgreSQL 17(`pgvector`, `PGroonga`) 저장소 모드(`AGB_DATABASE_URL`, `AGB_DB_MAX_CONNS`)와 SQLite에서 PostgreSQL로 1:1 이관하는 `agb migrate --source` 명령을 도입한다.
- PostgreSQL 모드에서는 기존 SQLite 모드와 의도된 API 차이가 있다. 프로젝트 목록에서 `GLOBAL`을 제외하고, 주제는 라벨로 통합해 쓰기 요청은 `410 topic_removed`, 이슈 `topic` 지정은 `422 topic_removed`로 거절한다. 마일스톤은 3단계(`planned`, `active`, `closed`)로 운영하며 `target_date`를 제거하고, `active` 마일스톤 범위 잠금(`422 milestone_scope_locked`)을 적용한다. 이슈 `parent`는 에픽으로 매핑하고 `depends_on`은 그래프 간선으로 저장한다.
- PostgreSQL 백업은 `pg_dump -Fc` 형식을 쓰며, SQLite 백업과 분리된 `AGB_BACKUP_PREFIX`와 임시 덤프 볼륨을 사용한다.

### 배포

- `.github/workflows/deploy.yml`에서 기본 SQLite 이미지와 `postgresql-client-17`을 포함한 PostgreSQL 런타임 이미지(`runtime-pg`)를 함께 발행한다.
- `deploy/compose.pg.prod.yaml`, `deploy/pg/`, `deploy/README.md`를 추가한다.

### 서버와 API

- PostgreSQL 도메인 스토어와 API를 더한다.
  - 에픽, 3단계 마일스톤, 가변 스펙, 불변 기록(본문 상한 2MiB), 실행 가능 이슈 큐(`ready`), 그래프 간선 생성과 후보 검토(`edges`), 기존 클래식 호환 라우트를 제공한다.
- 비동기 인제스트 파이프라인(`ingest_job`)을 더한다.
  - `SKIP LOCKED` 큐, `LISTEN/NOTIFY` 기반 `?wait=true` 대기, 시맨틱 청커, 자동 간선 추출을 제공한다.
- 하이브리드 컨텍스트 조회(`POST /v1/context/query`)를 더한다.
  - 한국어 전처리, PGroonga 전문 검색과 `pgvector` HNSW 벡터 검색의 RRF 결합, 리랭킹, 신뢰도 컷오프, 1-hop 이웃 확장을 지원한다.
  - 임베딩과 리랭킹은 Voyage 직결을 1차 경로로 쓰고 OpenRouter 폴백을 지원한다.
- 마이그레이션 `0002_activity_body_raw.sql`로 댓글 원본 바이트를 보존하고, PostgreSQL 이벤트 커서의 커밋 순서를 보장하기 위해 트랜잭션 advisory lock을 적용한다.

### CLI와 MCP

- `agb migrate`, `agb context`, `agb ready`, `agb edge`, `agb spec`, `agb record`, `agb epic`, 마일스톤 `plan`과 `start` 명령을 더한다.
- 표준 입출력 MCP 서버 `agb mcp`를 더한다.

### 웹

- 컨텍스트 검색(`/context`), 간선 후보 검토(`/review`), 스펙 이력(`/specs`), 3단계 에픽·마일스톤(`/stages`) 화면을 더한다.
- `/v1/health`의 `milestone_target_dates` 값에 따라 마일스톤 목표일 입력을 분기한다.

### 스킬과 문서

- `deploy/README.md`와 내장 스킬 `tool-agb`에 PostgreSQL 모드 차이와 신규 명령을 더한다.

## v0.16.0 (2026-11-27)

### 운영자 확인 사항

- 호환 단절: 구 이슈 확인 표시 API(`POST /v1/issues/{key}/acknowledge`, `DELETE /v1/issues/{key}/acknowledge`), CLI(`agb issue ack`, `agb issue unack`), 응답 필드(`acknowledged`, `acknowledged_at`, `acknowledged_by`, `agenda`의 `unacknowledged`)를 제거하고 opt-in 사용자 검증 게이트(`verification_state`, `POST`/`DELETE /v1/issues/{key}/verify`, `agb issue verify`/`unverify`, `agb release check`)로 대체한다. 이전 판의 CLI나 클라이언트가 구 확인 표시 경로를 호출하면 404를 받으며 `agb issue ack`/`unack`은 동작하지 않는다. 서버를 먼저 갱신한 뒤 모든 기기의 CLI와 스킬을 함께 갱신한다.
- 서버가 시작할 때 스키마 19에서 20(`session`), 21(`session` 대기 상태), 22(`issue_claim`), 23(`event`), 24(`message` 라우팅·답장), 25(`issue` 검증 상태), 26(`activity`·`issue_claim` 세션 인덱스)으로 차례로 이관한다. SQL 한 파일이 한 트랜잭션이고 파일마다 커밋한다. 이전 바이너리는 더 새로운 스키마를 만나면 시작을 거부하므로 태그만 되돌려서는 롤백할 수 없다. 배포 직전에 운영 데이터베이스의 SQLite 스냅샷을 떠 두고, 롤백은 스냅샷으로 복원한 뒤 이전 태그로 띄운다.

### 배포

- 배포 워크플로(`.github/workflows/deploy.yml`)의 컨테이너 이미지 빌드를 `linux/amd64`(`ubuntu-24.04`) 환경으로 전환하고, 릴리즈 이력에서 최신 `vX.Y.Z` 커밋 제목을 읽어 `RELEASE` 빌드 인자로 전달한다. 배포 잡을 자체 호스트 러너의 Docker Compose 배포 방식으로 전환한다.
- `k8s/prod/ingress.yaml`에 SSE 이벤트 스트림 전달을 위한 `nginx.ingress.kubernetes.io/proxy-buffering: "off"` 주석을 더한다.

### 서버와 API

- 에이전트 세션 등록과 부모·자식 트리, 대기 상태를 더한다.
  - 인증된 요청의 `X-Actor`와 `X-Session-Id`를 `session` 표(마이그레이션 20)에 자동 등록하고 마지막 호출 시각(`last_seen_at`, 1분 단위)과 호스트(`last_host`)를 갱신한다. 마지막 호출에서 30분이 지나면 `stale: true`로 계산한다.
  - `GET /v1/sessions`, `POST /v1/sessions`, `GET /v1/sessions/{actor}/{session_id}`, `PATCH /v1/sessions/{actor}/{session_id}`를 더한다. 부모·자식 세션 관계, 역할(`main`, `subagent`, `runner`), 맡은 이슈, 작업 위치(`location`)를 관리하며 자기 자신이나 자손을 부모로 지정하는 순환을 막는다. `last_project` 계산에 활동·문서·자원 활동과 이슈 점유 기록을 포함하며 조회 성능을 위해 `activity`·`issue_claim`에 `(actor_id, session_id)` 복합 인덱스를 더한다(마이그레이션 26).
  - 세션 대기 상태(`waiting_approval`, `waiting_input`, `waiting_external`)와 사유(`state_reason`, `state_at`)를 더한다(마이그레이션 21). 대기 중인 세션이 다음 쓰기 요청을 성공시키면 대기 상태는 자동으로 풀린다. `GET /v1/sessions?waiting=true` 필터와 `GET /v1/agenda`의 `waiting_sessions`(24시간 이내 유효 대기 세션), 결정 필요 항목별 `decisions.items[].waiting_sessions`를 돌려준다.
  - 세션 `location`의 원격 URL에서 자격 증명을 제거하고 저장소·브랜치를 정규화한다(원격이 없으면 호스트·워크트리·브랜치 기준). 같은 작업 위치를 쓰는 다른 활성·유효 대기 세션을 읽을 때 `location_conflicts`로 계산해 세션 응답에 포함한다.
- 만료가 있는 저장형 이슈 점유를 더한다.
  - `issue_claim` 표(마이그레이션 22)와 `POST /v1/issues/{key}/claim`, `DELETE /v1/issues/{key}/claim`, `GET /v1/issues/{key}/claims`를 더한다. 점유는 점유 세션의 마지막 호출에서 30분(대기 상태에서는 24시간) 동안 유효하다.
  - 유효한 점유가 있는 이슈는 다른 에이전트 세션의 점유나 상태 변경을 409로 막고, 만료된 점유는 바로 이어받을 수 있다(`taken_over`). 이슈 상태를 `doing`으로 옮기거나 `doing`에서 벗어나면 점유를 같은 트랜잭션에서 동기화하며 비활성 프로젝트의 점유를 차단한다. `holder`와 `stale`은 저장형 점유를 우선 쓰고, 점유가 없는 진행 이슈는 활동 기록으로 대체 계산한다.
- 통합 이벤트 스트림과 실시간 SSE 구독을 더한다.
  - 이슈, 프로젝트, 주제, 마일스톤, 기록 문서, 메시지, 세션, 점유의 모든 쓰기를 단조 증가 ID의 `event` 표(마이그레이션 23)에 같은 트랜잭션으로 저장한다.
  - 이벤트 조회 `GET /v1/events`와 SSE 구독 `GET /v1/events/stream`(`Last-Event-ID`, `project`, `kind` 접두사 필터, 20초 keepalive ping)을 더한다. 초기 검증 오류 시 JSON 오류 헤더를 유지하고 `Last-Event-ID` 오류 코드를 통일한다.
  - `GET /v1/stats` 응답에 장시간 SSE 연결 지표를 일반 `routes` 분포와 분리한 `streams` 필드를 더한다.
- 메시지 대상 지정·답장과 대소문자 정규화를 더한다.
  - 메시지에 대상 세션(`to_actor`, `to_session_id`), 대상 역할(`to_role`), 관련 이슈(`issue_id`), 답장 대상(`reply_to_id`)을 더한다(마이그레이션 24). `GET /v1/projects/{key}/messages`에서 `to_session`, `to_role`, `issue`, `reply_to` 필터를 지원하고, `to_session`이 지정된 메시지는 해당 세션의 기본·미확인 목록에만 보인다. 단건 조회(`GET /v1/messages/{id}`)는 직계 답장 배열 `replies`를, 목록과 단건 응답 모두 `reply_count`를 포함한다.
  - 메시지 프로젝트 키를 대문자로 정규화하고, `to` 필터와 확인 표시(`reader`, `unread_by`)의 이름 비교를 영문 대소문자 무시로 바꾼다(처음 저장한 원문 표기는 유지).
- opt-in 사용자 검증 게이트와 마일스톤 닫기 차단을 더한다.
  - 구 `acknowledge` 경로와 필드를 제거하고 이슈에 `verification_state`(`none`, `pending`, `verified`), `verification_note`, `verified_at`, `verified_by`를 더한다(마이그레이션 25).
  - `POST /v1/issues/{key}/verify`와 `DELETE /v1/issues/{key}/verify`를 더한다. 취소·삭제되지 않은 `pending` 이슈가 남아 있으면 마일스톤 닫기를 `409 unverified_issues`로 막는다. `GET /v1/agenda`와 `GET /v1/projects/{key}/overview`에 검증 필요 목록을 반영한다.
- 기기 승인 시 미선언 `agent` 행위자의 자동 등록을 더한다.
  - 서버에 미리 선언되지 않은 유효한 `agent` ID(영문 소문자·숫자 1~32자, `user` 행위자 제외)로도 `POST /v1/device-authorizations`를 요청할 수 있다. 사용자가 승인(`PATCH /v1/device-authorizations/{user_code}`)하면 해당 ID를 `agent` 행위자로 데이터베이스와 메모리 목록에 자동 등록하며 서버 재기동 뒤에도 유지된다. 승인 대기 조회 응답에 `new_actor` 필드를 더한다.
- `GET /v1/activity`의 `project` 쿼리에 프로젝트 키 정규화와 형식 검증을 적용하고, 세션 자동 등록의 동시 첫 요청 경합과 저장소 오류 전파를 보완한다.

### CLI

- 에이전트 세션 관리 명령 `agb session list`, `get`, `set`, `start`를 더한다. 부모, 역할, 이슈, 대기 상태(`--state`, `--reason`, `--reason none`), 작업 위치(`--location`, `--repo`, `--clear-location`)를 설정하고 자식 세션 ID를 발급한다. 자식·대기 세션 표에 `ACTOR`, `STATE`, 충돌 건수 열을 보인다.
- `agb issue comment --location`이 현재 세션의 작업 위치도 함께 갱신하고, 같은 작업 위치를 쓰는 다른 세션이 있으면 충돌 경고를 출력한다.
- 이슈 점유 명령 `agb issue claim <KEY>`, `agb issue unclaim <KEY> [--outcome done|abandoned] [--reason <사유>]`, `agb issue claims <KEY>`를 더한다. `claims` 표에 `ACTIVE` 열을 보인다.
- 이벤트 스트림 구독 명령 `agb watch [-p <KEY>] [--kind <접두사>] [--after <id>] [--timeout <기간>]`을 더한다. 조건에 맞는 첫 이벤트를 출력하고 종료 코드 0으로 끝난다.
- `agb msg put`과 `agb msg list`에 `--to-session`, `--to-role`, `--issue`, `--reply-to` 옵션을 더하고, 표 출력에 답장 수와 답장 상태를 보인다. 메시지 명령의 프로젝트 키를 정규화·검증하며 빈 `--as ""` 입력을 사용법 오류로 거절한다.
- 구 `agb issue ack`와 `agb issue unack`을 제거한다. `agb issue create`/`update`에 `--verification`, `--verify-note`를, `agb issue list`에 `--verification` 필터를 더한다. 사용자 검증 명령 `agb issue verify <KEY>...`, `agb issue unverify <KEY>...`와 미검증 항목 잔존 시 종료 코드 1로 알리는 `agb release check [-p <KEY>] [--milestone <M>]`를 더한다.
- `agb activity` 등 하위 명령 뒤에서도 공통 옵션(`--json`, `--fields`, `--text` 등)을 받을 수 있게 플래그 등록을 통합한다.
- `agb agenda` 표 출력에 대기 세션 목록과 결정 필요 항목별 대기 세션을 보인다.
- `agb hook session-start`가 `hook_actors`의 도구 이름을 대소문자 무시로 찾고, `.agb.json`과 서버 주소는 있으나 행위자가 비어 있으면 미확인 메시지를 확인하지 못했다는 안내 1줄을 출력한다. 훅 설정·안내에서 제어 문자를 치환한다.

### 웹

- 호스트별 세션과 부모·자식 서브에이전트 트리를 보여 주는 세션 관제 화면(`/sessions`)을 더한다. 상태 필터, 대기 상태 배지, 부모·자식 세션 작업 위치 충돌 경고 배지, 타임라인을 제공한다. 현황 화면에 대기 세션 카드와 결정 필요 항목별 대기 세션 표시, 대기 세션 전체 보기 링크(`/sessions?status=waiting`), 조회 오류 표시를 더한다.
- 주기 폴링을 `fetch` 기반 SSE 이벤트 스트림 구독으로 전환하고 사이드바에 실시간 연결 상태를 표시한다. 스트림이 끊겼을 때만 폴백 폴링을 켜며, 재연결 시 캐시 무효화 범위와 다중 마운트 처리를 보완한다.
- 구 확인 표시 UI를 제거하고 이슈 상세 화면의 사용자 검증 패널, 목록·보드 카드의 검증 필요 배지 및 필터, 현황 화면의 검증 필요·릴리즈 차단 표시를 더한다. 검증 요청 실패 시 입력 중인 메모를 유지한다.
- 기기 승인 화면(`/device`)에 미선언 에이전트 요청의 `신규 에이전트` 배지와 자동 등록 안내를 보이고, 승인 후 행위자 목록 캐시를 무효화한다.

### 스킬과 문서

- 내장 스킬 `tool-agb`(`SKILL.md`, `references/setup.md`)와 `README.md`에 세션·대기 상태, 작업 위치 충돌, 저장형 이슈 점유, 이벤트 스트림(`agb watch`), 메시지 대상 지정·답장·대소문자 무시 비교, opt-in 사용자 검증 게이트·`agb release check`, 미선언 `agent` 기기 승인 자동 등록, `find`/`recall`의 `semantic` 응답 필드 설명, 세션 시작 훅 행위자 미설정 안내를 반영한다.

## v0.15.1 (2026-11-17)

### 서버와 API

- 검색어 임베딩 요청을 5초 안에 먼저 시도하고, 실패하면 15초 총 한도 안에서 한 번 더 시도한다. 재시도 시도의 시간 제한은 `AGB_EMBEDDING_QUERY_TIMEOUT`(기본 10초)으로 바꿀 수 있다. 느린 임베딩 제공자에서 `semantic`이 `failed`로 떨어지는 빈도를 줄인다. 전에는 5초 한도에 한 번만 시도했다.

### CLI

- `agb find`와 `agb recall`의 응답 `semantic`이 `failed`일 때 의미 검색이 실패해 키워드 검색만 쓰고 있음을 알리는 문구를 보인다. 전에는 결과가 0건이면 기록이 없는 것처럼 보였다.
- `agb config`의 이전 형식 필드 이관이 같은 필드에 서로 다른 값이 있을 때 내리는 두 오류의 문구를 같은 절차로 만든다. 동작은 바뀌지 않는다.

### 문서

- `deploy/README.md`에 Ingress의 요청 본문 상한(10MiB)과 그보다 큰 `agb doc sync` 묶음이 413으로 거절될 수 있음을 적고, ServiceAccount와 Role 설명의 중복을 합친다.

## v0.15.0 (2026-11-17)

### 배포

- 운영 배포를 Docker Compose에서 k3s와 Argo CD GitOps로 이관한다. 매니페스트는 `k8s/prod/`(kustomization: namespace, rolebinding, pvc, deployment, service, certificate, ingress)에 두고, Argo CD Application은 `k8s/argocd/application.yaml`이 선언한다. 컨테이너는 3000 포트에서 받고(기존 8420) `AGB_ADDR=0.0.0.0:3000`이다. `deploy/k8s/`의 EndpointSlice 구성은 지운다. compose는 전환기 폴백으로 `deploy/compose.prod.yaml`에 남긴다.

### 서버와 API

- 기록 문서 일괄 등록 `POST /v1/projects/{key}/documents:batch`를 더한다. 본문 `{"documents": [...]}`의 항목은 `name`과 단건 등록과 같은 필드를 가지며, 1~100건을 한 트랜잭션에서 처리한다. 새 문서를 모두 먼저 넣은 뒤 관계를 풀기 때문에 서로를 `related`나 `supersedes`로 가리키는 문서를 한 번에 올릴 수 있다. 같은 이름에 다른 내용(`immutable`)이나 다른 메타데이터(`metadata_differs`)는 오류이며 오류 상세에 배치 안의 항목 위치가 들어간다. 요청 본문 상한은 문서 상한의 16배다.
- 메시지 제목에 제어 문자가 있으면 등록을 거절한다(422). 이미 저장된 메시지의 조회는 그대로다.
- 환경 변수 검증 오류가 입력 값을 120자까지만 보인다. 넘으면 `...(truncated)`를 붙인다.

### 운영자 확인 사항

- 이관 도입 이전 판의 CLI로 설정 파일(`config.json`)을 쓰면 `contexts`와 `current_context`가 유실될 수 있다. 같은 설정 파일을 쓰는 모든 기기의 CLI를 이 판 이상으로 갱신한 뒤에 `agb config set-context`로 접속 대상을 더한다.

### CLI

- CLI 설정 파일에 이름 붙인 접속 대상 `contexts`와 현재 대상 `current_context`를 더한다. 전역 옵션 `--context <이름>`과 환경변수 `AGB_CONTEXT`가 설정 파일의 `current_context`보다 앞선다. `agb config set-context <이름> [--url <주소>] [--actor <ID>] [--use]`, `use-context`, `list-contexts`, `current-context`, `delete-context`, `set-url`, `set-actor`가 대상을 관리한다. 로그인, 로그아웃, 토큰 저장과 기존 `agb config` 명령은 선택된 대상에 동작한다. `agb setup claude`가 훅이 쓸 토큰과 주소를 설정 파일에서 확인할 때는 `--context`와 `AGB_CONTEXT`를 보지 않고 설정 파일의 `current_context` 대상만 본다.
- 옛 설정 파일의 최상위 `url`, `token`, `tokens`, `actor`를 처음 읽을 때 `contexts.default`로 자동 이관하고, 원본을 `config.json.bak`으로 남긴다. 이미 있는 `.bak`은 덮어쓰지 않는다.
  - `contexts.default`에 같은 필드의 서로 다른 비어 있지 않은 값이 있으면 어느 값을 쓸지 정하지 않고 오류로 거부한다. 파일은 바뀌지 않으며 값을 쓰기 전에도 같은 검사를 한다. 행위자별 토큰은 행위자마다 같은 규칙이다. 한쪽이 비어 있으면 비어 있지 않은 값으로 채운다.
  - 알 수 없는 키는 지우지 않고 그대로 보존한다.
  - 이관 도입 이전 판의 CLI로 이 설정 파일을 쓰면 `contexts` 정보가 유실될 수 있으므로 CLI를 갱신해야 한다(운영자 확인 사항).
- 토큰은 `local`이 아닌 대상에서 행위자별 토큰, `AGB_TOKEN`, 설정 파일의 공용 토큰 순으로 고른다. `local` 대상은 행위자별 토큰, 로컬 시드 토큰, 설정 파일의 공용 토큰, `AGB_TOKEN` 순이다.
- `agb serve --local [--addr <주소>] [--data-dir <경로>]`을 더한다. 이 기기만 쓰는 로컬 서버로, `127.0.0.1`의 주소로만 받고 `AGB_TOKEN`과 `AGB_ACTORS`를 요구하지 않는다. 첫 실행 때 데이터 폴더의 `local-auth.json`에 공용 토큰과 에이전트 토큰(`claude`, `codex`, `gemini`)을 만들고 재시작해도 유지한다. 파일이 손상되었으면 거부한다. CLI의 `local` 접속 대상은 등록이 없어도 `127.0.0.1:8420`으로 해석되며 설정 파일에 토큰이 없으면 이 시드 토큰을 쓰고, 행위자를 주지 않으면 `owner`로 본다.
- `agb doc sync`가 서로 `related`나 `supersedes`로 참조하는 문서를 한 묶음으로 일괄 등록 API에 보낸다. 일괄 등록을 모르는 서버(404, 405)에서는 그 묶음을 문서마다 올리는 방식으로 넘어간다. 일괄 등록을 지원하는 서버에서 묶음의 한 문서가 조건에 맞지 않으면 묶음 전체가 취소되고 그 묶음의 문서는 올라가지 않는다. 같은 이름의 다른 내용(`immutable`) 충돌은 충돌한 문서를 충돌로 남기고 나머지 문서를 `rejected`로 남기며, 다른 메타데이터(`metadata_differs`), 순환(`cycle`), 값 위반(422), 본문 초과(413)는 묶음의 모든 문서를 `rejected`로 남긴다. 그 밖의 오류는 그대로 실패한다.
- `agb hook` 명령이 표준 입력을 읽을 때 1초 안에 끝나지 않거나 1MiB를 넘으면 읽기를 멈춘다. `.agb.json`을 찾을 때 불필요한 `git` 실행을 하지 않는다.
- `agb hook pre-commit`이 셸 명령의 구분자와 산술 확장을 따라가며 커밋 명령을 판정하고, `GIT_DIR`과 `GIT_WORK_TREE`로 커밋이 실행될 폴더를 정한다.
- `agb setup claude`가 `claude` 실행마다 60초 제한을 둔다. `~/.claude/skills`의 `tool-agb`가 링크 폴더이면 설치를 건너뛰고 그 사실을 알린다. 도움말의 제거 절차에 `claude plugin marketplace remove`를 더한다.
- `agb find` 도움말이 검색어 임베딩을 5초 안에 한 번만 시도하고 다시 시도하지 않는다고 적는다. 동작은 바뀌지 않는다.
- `agb hook pre-commit [--tool <이름>]`을 더한다. 도구 호출 전 훅이 부르는 명령이다. 표준 입력의 훅 JSON이 Bash 도구의 `git commit`이면 그 저장소의 기록 문서를 `agb doc check`와 같은 검사로 확인하고, 문제가 있으면 도구 호출을 거절하는 JSON(`hookSpecificOutput.permissionDecision`이 `deny`)을 표준 출력에 적는다. 사유에는 문제가 있는 파일과 `agb doc check`의 문제 문구가 들어가고 4,000자를 넘지 않는다. 사유의 첫 줄에 검사한 저장소의 경로가 들어간다.
  - 커밋으로 보는 명령은 명령 줄을 `&&`, `||`, `;`, `|`, `&`, 줄바꿈으로 나눈 명령 가운데 `git`으로 시작하고 하위 명령이 `commit`인 것이다. 앞의 환경변수 지정과 `git`의 `-C <경로>`, `-c <설정>`은 건너뛴다. 따옴표 안의 글, here-document의 본문, `#` 주석은 명령으로 보지 않는다. `git commit --dry-run`, `--help`, `-h`와 따옴표나 here-document가 닫히지 않은 명령 줄은 커밋으로 보지 않는다.
  - 저장소는 훅 JSON의 `cwd`에서, 명령 줄 첫 명령의 `cd <경로>`와 `git -C <경로>`를 따라 정하고, 그 저장소 최상위에 `.agb.json`이 있을 때만 검사한다. 커밋이 실행될 폴더를 정할 수 없으면 검사하지 않는다. 다른 자리나 다른 형태의 `cd`, `pushd`, `popd`가 커밋 앞에 있거나 커밋이 괄호나 중괄호 묶음의 안이나 뒤에 있을 때이고, `-C`가 절대 경로이면 그 경로로 정한다. `~`로 시작하거나 `$`가 든 경로와, Windows에서 `/c/...`처럼 `/`로 시작하는 경로는 풀지 않으므로 검사하지 않는다.
  - 검사하는 파일은 `agb doc check`에 파일을 주지 않았을 때와 같다.
  - 표준 입력을 읽지 못하거나, Bash 도구의 `git commit`이 아니거나, git 저장소가 아니거나, `.agb.json`이 없거나 읽지 못하거나, 검사가 실패하면 아무것도 출력하지 않는다. 행위자나 토큰이 없거나, 서버가 5초 안에 답하지 않거나 오류를 돌려주면 관계 확인만 건너뛴다. 모르는 옵션과 남는 인자는 무시한다. 어떤 경우에도 종료 코드는 0이고 표준 오류에 쓰지 않는다.
  - 행위자와 세션 ID는 `agb hook session-start`와 같은 순서로 정한다. 파일을 고치지 않고 서버에 쓰지 않는다.
- `agb hook <모르는 하위 명령>`이 뒤의 인자와 옵션이 무엇이든 아무것도 출력하지 않고 종료 코드 0으로 끝난다. 전에는 사용법 오류(종료 코드 2)였다. 이 CLI보다 새 플러그인이 아직 없는 훅을 불러도 도구 호출을 막지 않게 한다. 하위 명령 없는 `agb hook`과 `agb hook --help`, 다른 명령의 모르는 하위 명령은 전과 같다.
- `agb doc check`의 동작은 바뀌지 않는다.
- `agb doc get`이 프로젝트 키를 `--project`(`-p`)로도 받는다. `agb doc get -p <KEY> <파일명>`과 `agb doc get <KEY> <파일명>`이 같다. 둘을 함께 주거나 `--project`를 여러 번 주면 키가 모두 같아야 하고, 다르면 사용법 오류(종료 코드 2)다. 프로젝트는 하나만 받으므로 쉼표가 든 키도 사용법 오류다. `agb help doc show`도 `agb doc show`처럼 가까운 명령을 알린다.
- 모르는 하위 명령의 오류가 가까운 명령을 알려 준다. `agb doc show`는 `agb doc get`을, `agb issue comments`는 `agb issue comment`와 `agb issue activity`를 가리킨다. 별칭은 더하지 않아 두 명령은 여전히 실행되지 않는다(종료 코드 2).
- 하위 명령 없는 `agb config`가 사용법 오류 대신 하위 명령 목록을 표준 출력에 보이고 종료 코드 0으로 끝난다(`agb config --help`와 같다). 다른 명령 묶음은 전과 같이 하위 명령이 필요하다는 사용법 오류(종료 코드 2)다.
- `agb skill check`가 스킬이 설치되어 있지 않다고 알릴 때, 설치하지 않고 `agb skill show`로 읽어 쓰면 이 결과가 예상한 것이라고 덧붙인다. CLI가 서버보다 오래됐다고 알린 점검에서는 갱신 안내가 묻히지 않게 덧붙이지 않는다. 종료 코드는 그대로 1이다.

### Claude Code 플러그인

- Bash 도구 호출 전 훅(`PreToolUse`)이 `agb hook pre-commit --tool claude`를 부른다. 시간 제한은 15초다. 세션 시작 훅은 그대로다.
- v0.14.1 이하의 CLI(v0.14.0과 v0.14.1, `hook` 명령이 없는 그 전 버전)에 이 플러그인이 붙으면 Bash 도구 호출이 모두 막힌다. 옛 CLI가 모르는 하위 명령에 종료 코드 2로 끝나고, Claude Code가 도구 호출 전 훅의 종료 코드 2를 호출 거절로 처리하기 때문이다. CLI를 먼저 갱신하고 플러그인을 나중에 갱신한다.

### 스킬

- 내장 스킬 `tool-agb`의 설치 문서(`references/setup.md`) 2절에 커밋 전 검사가 막는 것과 통과시키는 것, 막혔을 때 할 일, CLI를 먼저 갱신해야 하는 이유를 더한다.
- 내장 스킬 `tool-agb`가 `agb doc get -p <PROJECT> <이름>` 형식, 댓글을 읽는 `agb issue activity`와 쓰는 `agb issue comment`의 구분, 스킬을 설치하지 않고 `agb skill show`로 읽어 쓸 때 `agb skill check`의 종료 코드 1을 안내한다.
- 내장 스킬 `tool-agb`가 본문 앞부분(처음 2,000자 안)에 할 일별 명령 표를 두고 각 줄에 상세 절을 가리킨다. 현황, 이슈 등록, 상태 변경, 댓글, 기록 문서, 검색, 값 뽑기(`--fields`, `--text`), 메시지의 명령 형식을 보인다. 긴 출력을 앞부분만 읽는 도구에서도 명령을 찾게 하려는 것이다.
- 내장 스킬 `tool-agb`의 "2. 등록할 때"가 단계 순서를 바꿔 중복 검색, 종류 고르기, 등록, 주제 붙이기를 최소 경로로 먼저 보이고, 조건부였던 마일스톤 배정을 그 뒤의 선택 단계로 옮긴다. 각 단계의 규칙과 필수 여부는 그대로다.
- 내장 스킬 `tool-agb`가 검토, 결정 필요, 미확인을 사용자에게 묻는 시점을 기본값으로 적고, 이 스킬을 쓰는 프로젝트의 규칙이 다른 시점을 정하면 그 규칙을 따르게 한다. 묻는 방법과 질문에 담을 내용, 이슈를 맡을 때 그 이슈에 걸린 항목만 묻는 범위, 결정 필요 항목의 답을 받기 전에는 그 이슈의 작업을 진행하지 않는 규칙은 그대로다.
- 내장 스킬 `tool-agb`의 참조 예시와 테스트 데이터의 참조 키를 일반 값으로 바꾼다. 동작은 바뀌지 않는다.

## v0.14.1 (2026-11-11)

### CLI

- `agb hook session-start`가 행위자 없이 실행돼도 조회할 수 있게 한다. 에이전트 도구가 직접 실행하는 훅에는 `AGB_ACTOR`가 없어, 설정 파일에 기본 `actor`를 두지 않은 기기에서는 훅이 아무것도 출력하지 않았다. `--tool <이름>` 옵션을 받고, 행위자를 `--actor`, `AGB_ACTOR`, 설정 파일 `hook_actors`의 그 도구 값(훅 행위자), 설정 파일의 `actor` 순서로 정한다. 모두 없으면 전과 같이 출력 없이 종료 코드 0이다. 훅 행위자는 이 명령만 읽고, 다른 명령의 행위자 결정은 바뀌지 않는다.
- `agb hook session-start`가 표준 입력 JSON의 `session_id`를 요청의 세션 ID로 쓴다. 세션 ID 형식에 맞지 않으면 전과 같이 `AGB_SESSION_ID`, 설정 파일의 `session_id`, 기본값 순서로 정한다. `--session-id`를 주면 그 값이 먼저다.
- `agb hook session-start`가 표준 입력 맨 앞의 UTF-8 BOM을 무시한다.
- `agb setup claude`가 실행 시점의 행위자(`--actor`, `AGB_ACTOR`, 설정 파일의 `actor`)를 요구한다. 행위자가 없거나, 그 행위자가 쓸 토큰이나 서버 주소가 설정 파일에 없으면 어떤 단계도 실행하지 않고 종료 코드 2로 끝난다. 훅은 설치를 실행한 셸의 환경변수 없이 실행되므로 `AGB_TOKEN`, `AGB_URL`, `--url`로만 준 값은 세지 않는다. 훅은 기본 설정 파일만 읽으므로 `--config`를 주면 같은 방식으로 끝난다. 스킬 설치 뒤에 설정 파일의 `hook_actors`에 `claude`의 값으로 그 행위자를 쓰고 한 줄로 알린다. 다시 실행하면 새 값으로 바꾼다.
- `agb setup claude`가 마지막에 훅과 같은 조회를 현재 폴더에서 한 번 하고 `훅 점검:` 한 줄을 출력한다. 환경변수와 옵션 없이 설정 파일의 값만으로 조회한다. 세션에 보일 메시지 건수이거나, 보이지 않을 이유(프로젝트를 판정할 수 없음, 서버에 닿지 않음, 서버 오류, 설정 오류)다. 점검 결과는 종료 코드를 바꾸지 않는다.
- 설정 파일에 도구 이름별 훅 행위자 `hook_actors`를 더한다. `agb config show`가 `hook_actors`를 표에서는 `<도구>=<행위자>` 목록으로, JSON에서는 객체로 보인다.

### Claude Code 플러그인

- 세션 시작 훅이 `agb hook session-start --tool claude`를 부른다. `--tool`을 모르는 옛 CLI는 그 옵션을 무시하고 전과 같이 동작한다. 옛 플러그인(`--tool` 없음)이 새 CLI를 부르면 훅 행위자를 건너뛰고 설정 파일의 `actor`를 쓴다.

### 스킬

- 내장 스킬 `tool-agb`의 설치 문서(`references/setup.md`) 2절에 `agb setup claude`의 행위자 요구, 훅 행위자, `훅 점검:` 줄의 뜻, 알림이 없을 때 확인할 것을 더한다.

## v0.14.0 (2026-11-11)

### 서버와 API

- 메시지에 읽은 쪽별 확인 표시를 더한다. 메시지는 여러 쪽이 읽을 수 있고, 읽은 쪽은 처리한 뒤 자기 이름으로 확인 표시를 남긴다. `POST /v1/messages/{id}/ack`(본문 `{"reader": "<이름>"}`)가 확인 기록(`message_id`, `reader`, `read_at`, `read_by`, `read_session`, `read_host`)을 남기고 200으로 돌려준다. 읽은 쪽 이름은 `to`와 같은 규칙(공백 없는 1~64자)이고 어기면 422다. 같은 읽은 쪽이 다시 확인하면 처음 기록을 그대로 돌려준다. 확인을 취소하는 경로는 없다. 없는 메시지는 404이고, 기간이 지났거나 지운 메시지도 확인할 수 있다. 활성 상태가 아닌 프로젝트의 메시지에는 새 확인 기록을 남기지 않는다(409 `project_not_active`).
- 메시지 목록(`GET /v1/projects/{key}/messages`)이 `unread_by=<이름>`을 받아 그 읽은 쪽이 확인하지 않은 메시지만 돌려준다. `to`, `all`, `limit`, `offset`과 함께 쓸 수 있다. 메시지 단건 응답(등록, 조회, 삭제)에 확인 기록의 배열 `reads`가 붙고, 목록 항목에는 없다. 조회와 목록은 확인 표시를 만들지 않으며, 확인 표시는 메시지의 삭제와 만료를 바꾸지 않는다.
- 마이그레이션 19: `message_read` 표(기본키 `(message_id, reader)`)를 더한다. 기존 행은 바뀌지 않는다. 변경 지문이 확인 기록의 수를 포함한다.

### 운영자 확인 사항

- 서버가 시작할 때 스키마 18에서 19로 이관한다. 이전 바이너리는 더 새로운 스키마를 만나면 시작을 거부하므로, 태그만 되돌려서는 롤백할 수 없다. 배포 직전에 운영 데이터베이스의 SQLite 스냅샷을 떠 두고, 롤백은 스냅샷으로 복원한 뒤 이전 태그로 띄운다. 절차는 `deploy/README.md`를 따른다.

### CLI

- `agb msg ack <ID>... [--as <이름>]`으로 메시지에 확인 표시를 한다. ID를 여러 개 주면 차례로 처리하고 처음 실패하는 ID에서 멈춘다.
- `agb msg list --unread [--as <이름>]`이 읽은 쪽이 확인하지 않은 메시지만 보인다. `--as`는 `--unread`와 함께 써야 하고, 따로 주면 사용법 오류(종료 코드 2)다.
- 읽은 쪽 이름은 `--as`가 없으면 명령을 실행한 저장소 `.agb.json`의 프로젝트 키다. `--project`로 다른 프로젝트의 메시지 공간을 가리켜도 같다. `.agb.json`이 없고 `--as`도 없으면 사용법 오류(종료 코드 2)다.
- `agb msg get`의 표 출력이 확인 표시를 읽은 쪽마다 `read` 줄로 보인다.
- `agb msg --help`와 `agb msg rm --help`가 처리한 메시지를 지우는 대신 확인 표시를 하라고 적는다.
- `agb hook session-start`를 더한다. 에이전트 도구의 세션 시작 훅이 부르는 명령이다. 표준 입력의 훅 JSON에서 `cwd`를 읽어(없으면 현재 작업 폴더) 그 저장소 `.agb.json`의 프로젝트를 찾고, 그 프로젝트 키가 확인하지 않은 메시지를 평문으로 출력한다. 건수와 프로젝트 키 한 줄, 메시지마다 한 줄(최대 20줄, 넘으면 남은 건수), 읽기와 확인 명령 한 줄이다. 서버 조회는 5초로 제한한다. `.agb.json`, 설정, 토큰이 없거나 서버에 닿지 않거나 서버가 오류를 돌려주거나 메시지가 없으면 아무것도 출력하지 않으며, 어떤 경우에도 종료 코드 0이고 표준 오류에 쓰지 않는다. 확인 표시는 만들지 않는다.
- `agb setup claude`를 더한다. `claude plugin marketplace add abyss-works/agent-board#main`, `claude plugin install agb@agent-board`, 스킬 설치를 차례로 하고 실패한 단계에서 멈춘다. 스킬은 `~/.agents/skills/tool-agb`에 쓰고, `~/.claude/skills`가 다른 폴더이면 거기에도 쓴다(그 폴더의 `tool-agb`가 링크이면 그대로 둔다). `claude` 실행 파일이 `PATH`에 없으면 아무것도 설치하지 않고 종료 코드 2다. 다시 실행해도 된다.

### Claude Code 플러그인

- 이 저장소가 Claude Code 마켓플레이스를 겸한다. 저장소 루트의 `.claude-plugin/marketplace.json`(마켓플레이스 이름 `agent-board`)이 `plugin/` 폴더의 플러그인 `agb`를 싣는다. 플러그인은 훅 설정만 담고, 세션 시작 훅(`SessionStart`, 제한 10초)이 `agb hook session-start`를 셸 없이 부른다. `plugin.json`에 `version`을 두지 않아 플러그인 판은 커밋을 따른다.
- 갱신 순서는 CLI 먼저, 플러그인 나중이다. `hook` 명령을 모르는 옛 CLI에서는 훅이 사용법 오류로 끝나 알림이 나오지 않고, 세션에는 훅 오류 알림만 보인다. 세션 시작은 막지 않는다.

### 스킬

- 내장 스킬 `tool-agb`의 설치 문서(`references/setup.md`) 2절에 `agb setup claude`의 설치, 갱신 순서, 제거를 더한다.
- 내장 스킬 `tool-agb`의 메시지 공간 절을 바꿨다. 읽는 쪽은 `agb msg list --unread`로 확인하지 않은 메시지를 받아 처리한 뒤 `agb msg ack`로 확인 표시를 한다. 처리했다는 이유로 메시지를 지우지 않는다.

## v0.13.4 (2026-11-11)

### 서버와 API

- 선택 환경 변수 `AGB_EMBEDDING_PROVIDER`를 더한다. 값은 JSON 객체이며(예: `{"order":["<공급자>"]}`), 서버는 내용을 해석하지 않고 색인과 검색어의 모든 임베딩 요청 본문의 `provider` 필드에 그대로 싣는다. 비우면 요청 본문은 전과 같다. 값이 JSON 객체가 아니면 서버는 기동하지 않는다. Compose 구성(`compose.yaml`, `deploy/compose.prod.yaml`)은 이 값을 빈 기본값으로 컨테이너에 전달한다.

## v0.13.3 (2026-11-11)

### 서버와 API

- API 변경: 문서 등록(`PUT /v1/projects/{key}/documents/{name}`)이 `location`을 더는 받지 않는다. 보내면 `unknown_field`로 400이다. 전에는 `location`을 `archived`, `imported`로 바꿔 읽었고, `content`와 `location`만 보낸 요청은 같은 원문이면 아무것도 바꾸지 않았다. 문서 응답(등록, 조회, 목록, 검색)에서 `location` 필드도 없앤다. 위치는 `archived`, `imported`, `state`로 읽는다. v0.8.x CLI는 문서를 올리지 못하므로 모든 호스트의 CLI를 v0.9 이상으로 갱신한다.
- 서버가 주소에 바인딩하지 못해 기동에 실패하면 이미 연 데이터베이스를 닫고 오류를 돌려준다. 전에는 파일이 열린 채로 남았다. `agb serve`는 기동에 실패하면 바로 종료하므로, 이 차이가 드러나는 곳은 같은 프로세스에서 서버를 다시 쓰는 경우(테스트 등)뿐이다.
- 검색어 임베딩 호출마다 서버 로그에 info 한 줄(`query embedding`)을 남긴다. 용도(`purpose`), 모델(`model`), 임베딩 응답의 `id`(`response_id`, 응답에 없으면 빈 값), 소요 시간(`duration_ms`), 결과(`result`: `ok`, `timeout`, `error`)를 담고 검색어 원문은 담지 않는다. 임베딩 응답 형식에 공급자 필드가 없으므로 공급자 이름은 남기지 않는다. 5초 제한을 넘긴 호출을 `timeout`으로 구분한다.

### 웹

- 사이드바에서 사용자 행위자를 바꿀 수 있다. 사용자 행위자가 둘 이상일 때만 행위자 이름이 선택 메뉴로 바뀌며, 고른 행위자는 저장되고 화면은 새 행위자로 다시 받는다. 서버가 행위자를 거절해 행위자를 다시 정할 때는 오래된 목록을 쓰지 않고 새로 받은 목록으로만 정한다.

## v0.13.2 (2026-11-10)

### 서버와 API

- `GET /v1/search`의 검색어 임베딩을 5초 안에 한 번만 시도한다. 전에는 시도마다 10초 제한에 실패하면 한 번 더 시도해 최악 20초가 걸렸다. 5초 안에 끝나지 않거나 실패하면, 10항 이하 질문은 키워드 결과로 답하고 `semantic`을 `failed`로 표시하며, 10항을 넘는 질문은 키워드 검색이 받지 못하므로 400으로 거절한다. 재시도를 없앴으므로 이 400이 전보다 자주 날 수 있다. 이 400의 메시지는 의미 검색이 실패했다는 원인과, 핵심어 10개 이내로 다시 찾거나 잠시 뒤 같은 질문으로 다시 시도하라는 다음 행동을 알린다. 백그라운드 색인의 임베딩 호출은 바뀌지 않는다.

## v0.13.1 (2026-11-10)

### 서버와 API

- 공용 토큰의 `GET /v1/actors`는 `X-Actor` 헤더 없이 부를 수 있다(`X-Session-Id`와 `X-Client-Host`는 전과 같이 필요하다). 클라이언트가 사용자 행위자를 알기 전에 목록을 받기 위해서다. 행위자 토큰, 다른 경로, 헤더가 있는 요청은 전과 같이 검사한다.

### CLI

- `agb msg --help`와 `agb msg rm --help`가 지운 메시지를 되돌릴 수 없다고 적는다. 메시지는 변경 이력과 복구를 두지 않는 만료형 데이터라 README의 설계 원칙에 예외로 적었다. 동작은 바뀌지 않는다.
- `agb issue comment --location`의 기본 저장소를 현재 폴더의 저장소 하나로 바꿨다. 전에는 그 아래 `project/` 저장소가 있으면 함께 기록했다. 저장소를 더 기록하려면 `--repo`(반복 가능)를 주거나 `.agb.json`에 `"location": {"repos": [".", "service"]}`처럼 적는다. 경로는 `.agb.json`이 있는 폴더 기준 상대 경로이고, 우선순위는 `--repo`, `.agb.json`, 현재 저장소 순이다. 옛 CLI는 `.agb.json`의 알 수 없는 키를 거절하므로, 모든 기기의 CLI를 이 판 이상으로 갱신한 뒤에 `location` 키를 넣는다. `--location`이나 `--status done`이 아닌 `issue comment`는 `.agb.json`을 읽지 않는다.
- `agb recall --help`가 문서에서 이슈로 가는 연결을 `issue`가 아니라 `about`으로 적는다. `agb graph`와 출력의 `edge` 값은 전부터 `about`이며 출력은 바뀌지 않는다.

### 웹

- 웹은 요청의 행위자를 `owner`로 고정하지 않고 서버에 선언된 사용자 행위자(`kind=user`)를 쓴다. 로그인할 때 목록을 받아 하나면 그것을 쓰고 여럿이면 고르게 하며, 고른 값은 브라우저에 저장한다. `AGB_ACTORS=me:user,claude:agent`처럼 `owner`가 없는 서버에도 접속한다. 로그아웃해도 행위자는 남기며, 다시 로그인할 때 목록에 있으면 묻지 않고 없으면 `owner`가 있을 때 `owner`를 쓴다. 토큰만 저장된 브라우저는 다음 접속 때 같은 규칙으로 정한다. 서버가 저장된 행위자를 거절하면(선언에서 빠진 경우) 행위자를 지우고 토큰은 둔 채 다시 정한다. `owner`가 있는 구성에서는 묻지 않으므로 달라지는 것이 없다. 화면에서 다른 사용자 행위자로 바꾸는 기능은 아직 없다.
- 개발 서버 프록시를 대상 하나(`/api`)로 줄였다. 대상 주소는 환경변수 `AGB_PROXY_TARGET`으로 정하고 기본값은 `http://127.0.0.1:8420`이다. 전에 있던 `/api/local`, `/api/staging`, `/api/prod` 경로와 화면의 인스턴스 선택은 없앴다. 브라우저에 저장된 토큰과 선택한 프로젝트의 저장 키가 바뀌지만, 운영 빌드에서 쓰던 값은 새 키로 옮기므로 로그인이 유지된다. 개발 서버에서 `/api/local` 등 옛 인스턴스로 저장한 토큰은 옮기지 않고 지우므로 한 번 다시 로그인해야 한다.

### 스킬

- 내장 스킬 `tool-agb`의 마일스톤 생성 규칙을 바꿨다. 사용자가 범위(버전 이름과 담을 이슈)를 고르면 에이전트가 마일스톤을 만들고 이슈를 배정한다. 범위를 고르지 않은 상태에서는 만들지 않는다.

## v0.13.0 (2026-11-10)

### 서버와 API

- `GET /v1/stats`를 더했다. 서버가 요청을 처리하며 메모리에 모은 지표를 돌려준다. 집계 시작 시각(UTC), DB 파일 크기(`db_bytes`), 라우트 패턴과 메서드별 요청 수, 5xx 오류 수, 처리 시간 합계와 최댓값, 고정 구간별 요청 수다. 지표는 DB에 저장하지 않아 서버를 다시 시작하면 0부터 다시 센다. 다른 읽기 API와 같은 인증을 쓴다.

### CLI

- `agb stats`를 더했다. `GET /v1/stats` 응답을 JSON(파이프)이나 표로 보이며 `--fields`와 `--text`를 따른다.

## v0.12.1 (2026-11-10)

### CLI

- `agb doc check`가 서식에 있는 관계 키(`supersedes`, `superseded_by`, `related`, `issue`)를 기록에서 생략해도 통과시킨다. 없는 관계 키는 빈 값으로 본다. 전에는 서식이 나중에 관계 키를 두게 바뀌면 그 전에 쓴 기록이 "키가 없습니다"로 실패했다. 서식의 그 밖의 키는 계속 필수이고, 관계 키가 있을 때의 값 검사는 그대로다.

## v0.12.0 (2026-11-08)

### 서버와 API

- 우선순위를 생략하고 등록한 이슈의 기본값이 행위자가 아니라 종류를 따른다. `bug`는 P1, `idea`와 `observation`은 P3, 그 밖의 종류는 P2다. 전에는 사용자 행위자가 등록한 이슈가 P1, 에이전트 행위자가 등록한 이슈가 P2였다. P0는 서버가 자동으로 매기지 않으며, 운영 장애, 데이터 손실, 보안 결함에 등록하는 쪽이 지정한다. 이미 등록한 이슈의 우선순위는 바뀌지 않는다.

### CLI

- `agb issue create --help`의 `--priority` 설명을 새 기본값에 맞췄다.

### 웹

- 이슈 등록 화면이 우선순위를 고르지 않았을 때 보여 주는 값을 서버 기본값과 같게 했다.

### 스킬

- 내장 스킬의 우선순위 기준을 등록한 출처가 아니라 영향으로 바꿨다. P0는 운영 장애, 데이터 손실, 보안 결함, 그 밖의 버그는 P1, `idea`와 `observation`은 P3, 나머지는 P2이며 사용자가 우선순위를 말하면 그대로 따른다.

## v0.11.0 (2026-11-08)

### 서버와 API

- 통합 검색(`GET /v1/search`)의 의미 검색이 필터를 먼저 적용한다. 프로젝트, 종류, 댓글 종류, 상태, 문서 상태 필터(기본값 포함)를 만족하는 출처만 거리 계산 대상으로 삼아, 필터에 걸리지 않는 더 가까운 항목이 후보 수를 채워 결과가 비던 문제를 없앴다. 허용 출처는 검색할 때마다 DB에서 읽으므로 색인 갱신 전에 바뀐 상태도 틀리지 않는다.
- 의미 검색 점수가 유사도 하한보다 낮은 항목을 결과에서 뺀다. 하한은 코드 상수 하나이고, 임베딩 모델을 바꾸면 다시 잡는다.
- 검색 결과 항목에 `semantic_score`(의미 검색이 찾은 항목의 코사인 유사도, 키워드로만 찾은 항목은 `null`)를 더했다.
- 응답에 `semantic`(`ok`, `disabled`, `failed`)을 더했다. `disabled`는 서버에 임베딩이 꺼진 경우, `failed`는 검색어 임베딩에 실패해 키워드 검색 결과만 돌려준 경우다.

### CLI

- `agb find`, `agb recall`이 `semantic`이 `failed`이면 결과 아래에 한 줄로 알린다. `agb recall`의 JSON 출력에 `semantic`이 있다. 도움말을 새 동작에 맞췄다.

## v0.10.1 (2026-11-08)

### 스킬

- 이슈 제목 형식과 다시 볼 조건의 예시를 특정 프로젝트와 무관한 일반 문장으로 바꿨다. 형식과 50자 상한은 그대로다.

## v0.10.0 (2026-11-08)

### 서버와 API

- 프로젝트, 주제, 마일스톤의 생성, 수정, 삭제 표시(`status`), 마일스톤의 닫기와 다시 열기를 기록한다. 기록은 행위자, 세션, 기기, 시각, 종류(`created`, `updated`)와 바뀐 필드의 이전 값과 새 값(`changes`, 이슈 활동 기록과 같은 `from`·`to` 형식)을 담고, 쓰기와 같은 트랜잭션에서 남긴다. 만들 때는 `from`이 `null`이다. 바뀐 것이 없는 수정은 기록하지 않는다. 이 기록 전에 만든 항목에는 생성 기록이 없다. `GET /v1/projects/{key}/activity`가 그 프로젝트와 주제, 마일스톤의 기록을 최신 순으로 돌려준다(`resource`는 `project`, `topic`, `milestone`, `id`는 주제나 마일스톤의 id이며 `resource` 없이 주면 400, `limit`, `offset`).
- 토큰을 폐기하면(기기 승인이 같은 행위자·기기의 이전 토큰을 폐기할 때는 승인한 요청) 폐기한 요청의 세션과 기기를 `revoked_session`, `revoked_host`로 남기고 토큰 응답에 담는다. 이 기록 전에 폐기한 토큰은 둘 다 `null`이다.
- 마이그레이션 18: `resource_activity` 표와 `(project_id, id)`, `(resource, resource_id, id)` 인덱스를 더하고, `token`에 `revoked_session`, `revoked_host` 열을 더한다. 변경 지문이 이 기록을 포함한다.
- 문서 관계를 제거해도 행을 지우지 않는다. `document_relation` 행에 제거 시각, 제거한 행위자, 세션, 기기를 적고, 조회, 그래프, 문서 상태, 유일성 검사에는 제거되지 않은 관계만 쓴다. 같은 관계를 다시 더하면 제거 표시를 풀어 되살린다. 문서를 올릴 때 이미 풀린 관계와 겹쳐 지워지던 가져온 문서의 풀리지 않은 관계도 같은 방식으로 제거 표시를 하고, 그때 풀리거나 제거된 관계의 이전 값과 새 값을 해당 문서의 활동 기록에 남긴다(전에는 풀리는 관계는 기록이 없었다). 마이그레이션 17: `document_relation`에 `removed_at`, `removed_by`, `removed_session`, `removed_host` 열을 더하고 다섯 인덱스를 제거되지 않은 행에만 걸리게 다시 만든다.
- 열린 이슈(`backlog`, `doing`, `review`)가 30일을 넘게 활동이 없으면 이슈 응답에 `dormant: true`를 붙인다. 이슈 단건, 목록, 보드, 큐, 현황, 안건이 같은 필드를 가진다. 마지막 활동은 `updated_at`과 마지막 활동 기록 중 늦은 쪽이라 댓글만 단 이슈도 최근으로 본다. 읽을 때 계산하며 저장하거나 이슈를 닫지 않는다. `GET /v1/issues?dormant=true`가 오래된 이슈만 거르고(`true`만 받는다), 안건의 프로젝트 항목에 오래된 이슈 수 `dormant`가 붙는다. 스키마 변경은 없다.
- 프로젝트별 메시지 공간을 더한다. 다른 호스트·세션·에이전트에 짧은 작업 맥락을 넘기는 임시 쪽지이고, 이슈나 기록 문서와 별개다. `POST`·`GET /v1/projects/{key}/messages`(목록은 `to`, `all`, `limit`, `offset`), `GET`·`DELETE /v1/messages/{id}`. 메시지는 받는 쪽 라벨(`to`, 공백 없는 1자 이상 64자 이하, 선택), 제목(1자 이상 200자 이하), 본문(64KiB 이하), 만료 시각을 가진다. 만료 기간(`ttl`)은 `24h`, `30m`, `3d` 형식이고 1분 이상 90일 이하이며 기본은 7일이다. 보낸 행위자, 세션, 기기를 함께 남긴다.
- 기간이 지난 메시지와 지운 메시지는 지워지지 않는다. 기본 목록(최신 순)에서만 빠지고, `all=true`로 목록에 넣을 수 있으며, 단건 조회는 `state`(`active`, `expired`, `deleted`)와 함께 항상 돌려준다. 삭제는 `deleted_at`을 적는 soft delete이고 영구 삭제나 주기적 정리는 없다. 목록 항목에는 본문이 없고 넣은 뒤 지난 시간 `age`가 있다.
- 마이그레이션 16: `message` 표와 `(project_id, deleted_at, expires_at)` 인덱스를 더한다. 변경 지문과 스냅샷이 메시지를 포함한다.
- 기록 문서의 종류(`kind`)를 고정 목록 대신 문자열로 받는다. 종류는 영문 소문자로 시작하고 영문 소문자, 숫자, `_`로 이루어진 1~32자다. 하이픈은 쓸 수 없다(파일명 `yyyy-mm-dd-HHMM-<종류>-<slug>.md`에서 종류와 slug를 가르기 위해서다). `other`는 전과 같이 가져온 문서에만 쓴다. `lesson` 같은 종류의 기록을 올리고 `?kind=lesson`으로 조회할 수 있다. 형식에 맞지 않는 `kind`는 전과 같이 422(올릴 때)와 400(`?kind=` 조회)이다.
- 마이그레이션 15: `document` 표를 같은 id로 다시 만들어 종류의 CHECK를 `decision`, `incident`, `report`, `implementation`, `other` 목록에서 길이 1~32자로 바꾼다. `other`는 가져온 문서에만 쓴다는 제약은 남긴다. `document_relation`, `document_activity`, `issue_ref`의 행은 그대로 옮기고, `similar_document`는 비우고 다시 계산한다.

### 운영자 확인 사항

- 서버가 시작할 때 스키마 14에서 15로, 이어서 16, 17, 18로 이관한다. SQL 한 파일이 한 트랜잭션이고 파일마다 커밋하므로, 실패하면 마지막으로 끝난 버전에 남아 다음 시작 때 이어서 시도한다(18에서 실패하면 버전 17). 이전 바이너리는 더 새로운 스키마를 만나면 시작을 거부하므로, 태그만 되돌려서는 롤백할 수 없다. 배포 직전에 운영 데이터베이스의 SQLite 스냅샷을 떠 두고, 롤백은 스냅샷으로 복원한 뒤 이전 태그로 띄운다.

### CLI

- `agb project activity <KEY>`를 더한다. 프로젝트와 그 주제, 마일스톤의 생성·수정 기록을 최신 먼저 보이고, 행마다 시각, 행위자, 종류, 대상(`milestone#2`), 바뀐 필드의 이전 값과 새 값이 있다. `--resource`(`project`, `topic`, `milestone`), `--id`(`--resource`와 함께만), `--limit`, `--offset`을 받는다.
- `agb issue list --dormant`, `agb search --dormant`가 30일 넘게 활동이 없는 열린 이슈만 보인다. 표에는 오래된 이슈가 하나라도 있으면 `DORMANT` 열이 붙는다. `agb agenda`는 오래된 이슈가 있는 프로젝트에 `== 오래됨: N ==` 한 줄을 보인다.
- 이슈 제목 형식 규칙을 스킬의 "2. 등록할 때"에 더하고 `agb issue create --help`에 요약한다. 형식은 종류별로 `feature` `<사용자>는 <무엇>을 할 수 있다`, `bug` `<위치>에서 <현상> 문제 수정`, `design` `<주제> 결정`, `idea` `<무엇> 검토`, `observation` `<대상>의 <현상> 관찰`이고, 50자 이내이며 이슈 키, 날짜, 내부 용어를 쓰지 않는다. `agb template list`와 템플릿 API의 `title_rule`도 같은 형식으로 바뀐다. 서버는 제목을 전과 같이 1~200자만 검사하고 기존 이슈 제목은 바꾸지 않는다.
- `agb --version`이 `agb version`과 같은 출력을 낸다. 전에는 "flag provided but not defined: -version"으로 실패했다.
- `find`, `recall`, `search`, `issue list -q`, `doc search`의 help와 `agb` 사용법이 실제 일치 방식을 적는다. `find`와 `recall`은 키워드 검색(모든 단어 포함, 접두 일치)과 의미 검색(서버가 임베딩 API를 켠 때만)의 순위를 합쳐 정렬한다. 의미 검색은 필터(옵션을 주지 않아도 걸리는 기본 상태 필터 포함)를 걸기 전에 전체에서 고르므로 보태는 결과가 적을 수 있고, 유사도 하한이 없다. 의미 검색을 쓸 수 없으면 키워드 검색만 한다. `search`, `issue list -q`, `doc search`는 키워드 검색만 한다. 검색 동작은 바뀌지 않는다.
- `agb msg put`, `list`, `get`, `rm`을 더한다. `put`은 `--title`, `--to`, `--ttl`, `--body`, `--body-file`(`-`는 표준 입력)을 받고, 프로젝트는 `-p`나 `.agb.json`에서 정한다. `list`는 `--to`, `--all`을 받는다. `--fields`, `--text`, `--table`을 따르고, 예를 들어 `agb msg get <ID> --fields body --text`는 본문만 그대로 출력한다.
- `.agb.json`의 `documents[].kind`, `doc put --kind`, `doc list --kind`, `doc search --kind`가 종류의 형식만 검사한다.
- `doc new <종류>`가 `new.template`의 `{kind}`를 바꾼 서식 파일이 있는 종류를 만든다. 서식이 없으면 종류의 서식이 없다고 알린다.
- `doc check`가 `.agb.json`에 `new`가 있는데 파일 종류의 서식이 없으면 그 파일의 문제로 알린다. 전에는 참고로만 알렸다. `new`가 없을 때는 전과 같이 참고로 한 번 알린다.
- `agb help doc-format`, `doc new`, `doc put`, `doc list`, `doc search`, `doc check`의 help에서 종류의 고정 목록을 지우고 형식과 서식 기준을 적는다.

- 공통 옵션 `--text`를 더한다. `--fields`와 함께 쓰면 JSON 대신 행마다 한 줄, 필드는 탭으로 구분해 출력한다. 행은 목록 응답의 `items` 항목이고, 그 밖에는 모든 경로가 같은 배열로 시작할 때 그 배열의 원소, 아니면 응답 전체다. 행이 하나이고 필드도 하나일 때만 값을 그대로 출력한다(문자열은 이스케이프 없이, 배열은 원소마다 한 줄, null은 빈 줄, 없는 필드는 출력 없음). 그 밖에는 문자열의 역슬래시, 탭, 줄바꿈, 캐리지 리턴을 `\\`, `\t`, `\n`, `\r`로 바꾼다. 숫자와 true/false는 JSON 글자 그대로, null과 없는 필드는 빈 칸이고, 배열과 객체는 한 줄 JSON이다. 키를 여러 개 준 명령(`issue get K1 K2`)은 응답마다 한 행씩 한 표가 된다. 목록 응답의 최상위 키(`total`)는 텍스트로 읽을 수 없다. `--table`과 함께 주면 `--text`가 이긴다.
- `--fields`가 점 경로(`files.name`)를 받는다. 배열을 만나면 원소마다 적용하고, JSON 출력도 같은 구조를 유지한다. 경로는 목록 응답에서도 항목 기준이다. 텍스트에서 경로가 배열을 지나면 그 칸은 값의 배열이고, 경로가 없는 원소는 null로 자리를 지키며, 겹친 배열은 한 겹으로 편다. 없는 키는 JSON에서 전과 같이 건너뛴다.
- `--fields`에 필드 이름이 없거나(`--fields ,`) `--text`만 주면 요청을 보내기 전에 사용법 오류(종료 코드 2)로 끝난다.
- `doc sync`, `doc check`, `recall`이 `--fields`, `--text`를 따른다. 옵션이 없을 때의 출력과 종료 코드는 그대로다.
- `agb --help`에 `--fields`와 `--text`의 규칙과 예시를 더한다.

### 웹 클라이언트

- 이슈 목록 행과 보드 카드에 오래된 이슈의 `오래됨` 배지를 달고, 목록 필터에 `오래됨`을 더한다.
- 기록 문서의 종류 필터가 알려진 종류에 지금 불러온 목록에 나온 종류를 합쳐 보인다. 레이블이 없는 종류는 이름 그대로 보인다.

### 스킬

- `SKILL.md`의 현황 보기 절에 오래됨 항목을 닫을지 판단할 대상으로 본다는 한 줄을 더한다.
- `SKILL.md`의 `agb doc new` 안내에서 종류가 저장소의 서식으로 정해진다고 적는다.
- `SKILL.md`에 agb의 JSON을 스크립트로 가공하지 않고 `--fields`, `--text`로 고른다는 원칙과 용도별 명령 표를 더한다.

## v0.9.1 (2026-11-08)

### CLI

- 주제 help `agb help repo-config`(`.agb.json`의 키, 규칙, 예시), `agb help doc-format`(기록 문서의 형식, 메타데이터, 상태, 참조 표기, 오류 코드와 대처, 형식에 맞지 않는 문서 올리기), `agb help migrate-v0.8`(v0.8에서 옮겨 오는 절차)을 더한다. `agb --help`가 주제 목록을 보이고, `agb init --help`, `agb doc --help`, `agb doc put --help`가 해당 주제를 가리킨다.

### 스킬

- 기록 문서의 세부 명세(`references/documents.md`의 메타데이터, 상태, 참조 표기, 오류 코드, `.agb.json` 스키마와 예시, 맞지 않는 문서 올리기, v0.8 이관)를 CLI help로 옮기고 스킬에는 가리키는 문장만 남긴다. `references/documents.md`에는 무엇을 올릴지 정하는 규칙만 남는다.
- `SKILL.md`에서 CLI help와 겹치는 세부(`recall`, `find`, `graph`, `doc search`, `doc sync`, `doc new`, `doc check`, `doc put`, `digest`, `agenda`의 옵션과 출력 항목, 이슈 참조 종류, 상태 사유와 댓글 요약의 길이 한도)를 지우고 `agb <명령> --help`를 가리키게 한다. `agb recall --help`에 출력 읽는 법(연결 방향, 대체 관계 줄, JSON 필드)을 더한다.

## v0.9.0 (2026-11-07)

### 운영자 확인 사항

- 서버를 먼저 배포한 뒤 CLI를 갱신한다. 새 CLI의 `doc put` 메타데이터 인자, `doc archive`, `doc link`, `doc activity`, `--state` 필터는 이전 서버에서 실패한다.
- 서버가 시작할 때 스키마 13에서 14로 이관한다. SQL 단계와 Go 백필 단계가 한 트랜잭션이고, 실패하면 버전 13에 남아 다음 시작 때 다시 시도한다. 이전 바이너리는 더 새로운 스키마를 만나면 시작을 거부하므로, 태그만 되돌려서는 롤백할 수 없다. 배포 직전에 운영 데이터베이스의 SQLite 스냅샷을 떠 두고, 롤백은 스냅샷으로 복원한 뒤 이전 태그로 띄운다. 운영 데이터베이스의 사본에서 먼저 이관을 돌려 본다.
- 구 CLI 호환: 이번 판과 이후 패치 판(v0.9.x)에서 서버는 구 CLI의 문서 등록 요청(`content`와 `location`)을 받는다. `location`을 `archived`, `imported`로 바꿔 읽고 응답에는 계산한 `location`을 넣는다. 구 CLI가 옮긴 파일을 다시 올려도 서버의 문서는 바뀌지 않는다. 호환은 그 뒤의 판에서 없앨 수 있으므로 모든 호스트의 CLI를 갱신한다. 구 CLI의 `doc search --location`은 400이다.
- 문서를 올리는 저장소는 저장소 최상위에 `.agb.json`을 만들어야 한다. 새 CLI는 이 파일이 있는 저장소에서만 문서를 자동으로 올린다. 이전 CLI가 하던 폴더 규칙은 CLI와 서버에서 없어졌으므로 저장소가 `documents` 규칙으로 쓴다. 만드는 법과 예시는 스킬의 `references/documents.md`에 있다.

### 서버와 API

- 마이그레이션 14: 기록 문서의 `location`을 없애고 `archived`, `imported`, `path`를 더한다. 새 표 `document_relation`에 `supersedes`, `related`, `about` 관계를 두고, `document_activity`에 아카이브와 관계를 고친 이력을 둔다. `issue_ref`에 풀린 대상(`target_issue_id`, `target_document_id`)을 더한다. 이관은 `history`를 일반 문서로, `archive`를 아카이브로, `legacy`를 가져온 문서로 옮기고 프런트매터의 `supersedes`, `related`, `issue`를 관계로 옮긴다. 문장이 섞인 `supersedes`는 `related`로 내린다. 따옴표로 감싼 값 뒤의 글도 문장으로 본다. 문서 이름은 그대로다. `similar_document`는 비우고 다시 계산한다.
- 문서 상태 `current`, `superseded`, `archived`는 저장하지 않고 계산한다. 우선순위는 아카이브, 대체됨, 유효 순이다.
- `PUT /v1/projects/{key}/documents/{name}`은 `content`만 필수이고 `kind`, `date`, `title`, `tags`, `supersedes`, `related`, `issues`, `archived`, `imported`, `path`를 받는다. 값은 인자, 프런트매터, 대체값 순으로 정한다. 응답에 `warnings`가 붙는다. 같은 원문에 다른 메타데이터는 409 `metadata_differs`다. 일반 문서는 `title`이 필수이고 풀리지 않는 참조는 422 `unresolved`다. 가져온 문서(`imported`)는 형식을 느슨하게 보고 풀리지 않는 참조를 경고로 두었다가 대상이 올라오면 푼다.
- 기록 문서 크기 상한을 256KB에서 1MB(1048576바이트)로 올린다. `PUT` 요청 본문의 상한은 JSON 이스케이프를 고려해 문서 상한의 6배에 64KB를 더한 값이고, 다른 요청은 그대로 1MiB다. `agb doc sync`는 1MB를 넘는 파일을 `skipped`로 알린다. 마크다운이 아닌 첨부와 고칠 수 있는 임시 문서 자리는 두지 않고, 결정 기록의 `status`, `decided_by`는 필드로 저장하지 않는다.
- 서식 안내 주석 검사는 서버에서 빼고 클라이언트의 `doc check`가 한다.
- `POST`와 `DELETE` `.../documents/{name}/archive`, `.../relations`로 아카이브 표시와 관계를 고치고, `GET .../activity`가 그 이력을 돌려준다. 원문, 종류, 날짜, 제목, 태그는 고칠 수 없다.
- `GET /v1/documents`와 `GET /v1/search`가 문서 `state` 필터를 받는다. 기본은 `current`다. `GET /v1/documents`는 `imported` 필터를 받고 `location`은 400이다. 통합 검색은 이슈와 댓글에 `status` 필터(`open`, `closed`, `all` 또는 상태 이름)를 받고, 항목마다 `status`, `state`, `supersedes`, `superseded_by`가 붙는다.
- `GET /v1/graph`는 문서의 간선을 관계 표에서 읽고 `state`(`current`, `all`)를 받는다. 기본은 대체됨·아카이브 이웃을 접고 노드의 `folded`에 개수를 둔다. `digest`와 `similar` 후보는 유효한 문서만 쓴다.
- 이슈 참조 `doc:`가 `doc:PROJECT/이름`으로 다른 프로젝트의 문서를 가리킬 수 있다. 같은 프로젝트에 그 이름의 문서가 있으면 그 문서가 먼저다.
- 문서 등록의 `location`이 빈 문자열이어도 세 값(`history`, `archive`, `legacy`) 밖이면 422다. 프로젝트 없음(404), 활성이 아님(409)이 값 위반(422)보다 먼저 나간다.
- `supersedes`, `related`의 값 `none`(소문자)과 빈 값을 관계 없음으로 받는다. 프런트매터와 요청 인자 양쪽에 적용하고, 목록 안의 `none`과 빈 항목은 건너뛴다. `agb doc check`도 같은 규칙을 따른다. `POST .../relations`의 `target`은 바뀌지 않는다.
- 백업 변경 감지가 `embedding`, `similar_document` 표의 변경도 본다. 임베딩만 바뀐 주기에도 백업이 만들어져, 복원 뒤 다시 임베딩하는 비용이 줄어든다.

### CLI

- `agb init -p <KEY>`: 저장소 최상위에 규칙이 빈 `.agb.json`을 만든다. 이미 있으면 덮어쓰지 않고 실패한다.
- `.agb.json`: `project`, `auto_sync`, `documents`(glob 규칙, 이름 방식 `base`/`path`, 기본 `kind`/`archived`/`imported`), `new`(서식 경로, 출력 폴더, 채울 값), `follow_up_headings`. 알 수 없는 키와 잘못된 값은 오류다.
- `agb doc put`은 `--kind`, `--date`, `--title`, `--tag`, `--supersedes`, `--related`, `--issue`, `--archived`, `--imported`, `--path`로 메타데이터를 따로 넘기고 서버의 경고를 출력한다. 원문 바이트는 바꾸지 않는다.
- `agb doc archive`, `unarchive`, `link`, `unlink`, `activity`: 올린 문서의 아카이브 표시와 관계를 고치고 이력을 본다. 409 `metadata_differs`에는 이 명령을 안내한다.
- `agb doc sync`와 자동 등록은 `.agb.json` 규칙에 맞는 파일 중 서버에 없는 것만 이름순으로 올린다. 위치를 옮기는 `moved`는 없어졌다. 서버에 있는 문서의 메타데이터 차이는 고치지 않는다. 커밋했고 바뀌지 않은 파일만 올리는 동작은 그대로다. 서버의 경고를 `warnings`로 알린다.
- `agb doc check`는 `title`, `supersedes`와 `related` 값의 형식(문서 이름), 남은 HTML 주석을 검사하고 참조 대상이 서버에 있는지 조회한다. `agb doc new`는 `.agb.json`의 `new` 설정을 읽는다.
- `agb find`는 기본으로 열린 이슈와 유효한 문서를 찾고 `--status`, `--state`로 넓힌다. `agb recall`은 `--status`, `--state`를 받는다. `find`, `recall`, `doc list`, `doc search`는 상태 열과 `supersedes`, `superseded_by`를 보인다. `doc list`, `doc search`는 `--location`을 없애고 `--state`, `--imported`를 받는다. `doc get`은 상태와 관계를 보인다. `agb graph --state all`과 접힌 이웃 표시를 더한다.
- CLI가 더는 쓰지 않는 `AGENTS.md` 해석, 폴더 상수, 이전 체계 경로 판별을 지운다.
- `agb doc check`가 본문의 `<신설 2021.11.30>` 같은 숫자가 든 꺾쇠 표기를 자리표시자로 보지 않는다. 숫자가 없는 `<왜 필요했는지>` 같은 서식 자리표시자는 계속 잡는다.
- 토큰 선택 순서를 설정 파일의 행위자별 토큰, `AGB_TOKEN`, 설정 파일의 공용 토큰으로 바꾼다. 이전에는 `AGB_TOKEN`이 행위자별 토큰보다 앞서, 셸에 공용 토큰이 있으면 에이전트 행위자의 요청이 403이었다. 행위자별 토큰이 없는 행위자와 설정 파일이 없는 사용은 그대로다.
- `agb issue comment --status done`은 작업 위치 댓글이 없는 이슈에서 경고를 내지 않는다. 작업 위치가 있는데 병합 커밋을 찾지 못할 때만 경고한다.

### 웹 클라이언트

- 기록 문서 목록의 위치 필터를 상태 필터로 바꾼다.

### 에이전트 스킬

- 기록 문서 절을 `.agb.json` 기준으로 고치고, 문서 형식, 메타데이터, 상태, 오류 코드, `.agb.json` 스키마, 형식에 맞지 않는 문서를 올리는 법, v0.8에서 옮겨 오는 절차를 담은 `references/documents.md`를 더한다.
- `find`, `recall`, `graph`의 상태 기본 범위와 넓히는 법을 안내한다.
- 프로젝트 키를 `.agb.json`의 `project`나 사용자가 준 키로 정하게 하고, 작업 위치 댓글의 계기를 "작업을 멈출 때"로 맞추며, 스킬 본문에서 바깥 프로젝트의 문서와 폴더 구조를 전제한 문장을 뺀다.

## v0.8.1 (2026-11-07)

### 서버와 API

- 검색어 임베딩이 실패하면 한 번 더 시도한다. 시도마다 제한 시간(10초)을 따로 둔다. 요청이 이미 끝났으면 다시 시도하지 않는다. 이전에는 임베딩 API가 한 번 늦으면 의미 검색 없이 키워드로 물러나, 10항을 넘는 질문이 400으로 거절되었다.

## v0.8.0 (2026-11-07)

### 운영자 확인 사항

- 서버가 시작할 때 스키마 8에서 13까지 마이그레이션을 적용한다. 이전 바이너리는 더 새로운 스키마를 만나면 시작을 거부하므로, 태그만 되돌려서는 롤백할 수 없다. 배포 직전에 운영 데이터베이스의 SQLite 스냅샷을 떠 두고, 롤백은 스냅샷으로 복원한 뒤 이전 태그로 띄운다. 절차는 `deploy/README.md`를 따른다.
- 선택 환경 변수 `AGB_EMBEDDING_API_KEY`, `AGB_EMBEDDING_URL`, `AGB_EMBEDDING_MODEL`, `AGB_EMBEDDING_QUERY_PREFIX`, `AGB_EMBEDDING_INTERVAL`을 더한다. 모두 생략하면 의미 검색이 꺼지고 키워드 검색만 한다. 키를 지정하면 URL과 모델도 필요하다. Compose 구성(`compose.yaml`, `deploy/compose.prod.yaml`)은 이 값들을 빈 기본값으로 컨테이너에 전달한다.
- 서버를 먼저 배포한 뒤 CLI를 갱신한다. 새 명령 `agb find`, `agb graph`, `agb recall`과 `agb issue comment --kind`는 이전 서버에서 실패한다.

### 서버와 API

- 마이그레이션: 댓글 종류(9), 기록 문서 표 재생성(10), 댓글 검색 색인(11), 임베딩 저장(12), 비슷한 문서 표(13).
- `GET /v1/search`: 이슈, 댓글, 기록 문서를 한 번에 찾아 관련도 순으로 돌려준다. 항목마다 종류, 프로젝트, 출처 키, 시각, 일치 부분이 있고 프로젝트, 출처 종류, 댓글 종류로 거른다.
- 의미 검색: 임베딩 API 키를 지정하면 서버가 이슈, 댓글, 기록 문서를 900자 단위로 나눠 주기적으로 임베딩해 저장하고, 통합 검색이 키워드 순위와 의미 순위를 RRF로 합친다. 의미 검색이 켜져 있으면 10항을 넘는 질문도 받는다. 검색어 임베딩 제한 시간은 10초다.
- `GET /v1/graph`: 이슈나 기록 문서에서 `depth`(1~2)만큼 닿는 노드와 간선을 돌려준다. 간선은 상위 이슈, 선행 이슈, 참조(`issue:`, `doc:`), 기록 문서 프런트매터의 `issue`, `supersedes`, `related`에서 만든다. 다른 참조는 이슈 노드의 `refs`로 돌려준다.
- `similar` 간선: 임베딩이 비슷한 기록 문서를 문서마다 최대 3개 골라 점수와 함께 잇는다. 점수 하한은 0.70이고, 명시 연결이 없는 쌍만 더하며, 의미 검색이 꺼지면 보이지 않는다.
- 댓글 종류 `comment_kind`: 활동 기록에 열을 더한다. 값은 `decision`, `finding`, `lesson`이고 진행 기록과 댓글이 아닌 기록은 null이다. `POST /v1/issues/{key}/comments`가 `comment_kind`를 받고 모르는 값은 422다. `GET /v1/activity`가 `comment_kind` 필터(쉼표 OR)를 받는다.
- 기록 문서 위치 `legacy`와 종류 `other`: `decisions/`, `reports/`, `incidents/` 바로 아래 문서와 `archive/` 하위 폴더의 문서를 상대 경로 이름으로 받는다. 종류는 폴더나 프런트매터에서 정하고 알 수 없으면 `other`다. 프런트매터는 선택이다. 이전 체계의 `.example.md` 서식은 문서로 받지 않는다.
- 서식 안내 주석이나 자리표시자 프런트매터가 남은 기록 문서는 422(`validation_failed`, 필드 `content`)로 거절한다.

### CLI

- `agb find`: 통합 검색.
- `agb recall "<질문>"`: 질문 하나로 관련 결정, 사고, 이슈와 그 연결을 찾는다.
- `agb graph <키>`: 결정 그래프. `graph`와 `recall`은 `similar` 간선의 점수를 보인다.
- `agb issue comment --kind`, `agb activity --comment-kind`: 댓글 종류를 지정하고 거른다. 활동 표는 종류를 `[decision]`처럼 앞에 붙인다.
- `agb doc search --location`: 위치 필터.
- `agb doc new`: 서식에서 새 기록 문서 파일을 만든다.
- `agb doc check`: 기록 문서의 서식 흔적을 커밋 전에 검사한다.
- `agb doc sync`와 자동 등록이 이전 체계 기록과 `archive/` 하위 문서를 위치 `legacy`로 올린다. 256KB를 넘는 파일은 `skipped`로 알리고, `legacy` 문서의 후속 항목은 알리지 않는다. `agb doc put`은 저장소 루트 기준 상대 경로로 `legacy` 문서를 올린다.
- `agb doc sync`는 커밋했고 바뀌지 않은 파일만 올린다. 나머지는 `skipped`로 알리고, git 저장소가 아니면 올리지 않고 실패한다.

### 웹 클라이언트

- 활동 기록에 댓글 종류를 보인다.
- 문서 종류 `other`와 위치 `legacy`를 표시한다.

### 에이전트 스킬

- 과거 기록 찾기를 통합 검색, `recall`, `graph`로 안내하고 `similar` 간선을 추정 연결로 읽는 법을 더한다.
- 댓글 종류와 결정·사고 기록 규칙, 기록 문서 작성 절차(`doc new`, `doc check`)를 더한다.
- 이전 체계 기록 수집과 `.example.md` 서식 제외 규칙, 세션 종료 때 `doc sync` 대상과 git 저장소 조건을 더한다.

## v0.7.0 (2026-11-05)

### 서버와 API

- 참조 종류에 `commit`, `jira`, `mr`, `adr`을 더한다.
- `GET /v1/issues`가 `ref` 매개변수를 받는다. 값까지 같은 참조가 붙은 이슈를 찾고, 반복하면 AND다.

### CLI

- `agb issue list`, `agb search`의 `--ref <종류:값>`.
- `agb doc list`: 서버의 기록 문서 목록(프로젝트, 종류, 위치 필터, 날짜 최신 순).
- `agb doc sync`는 새로 올린 문서에서 "남은 것", "미확인", "후속"이 든 `##` 절의 항목을 `follow_ups`로 출력한다. `agb doc put`은 처음 등록한 문서의 같은 항목을 표준 오류에 출력한다.
- 현재 폴더의 저장소가 `AGENTS.md`에 지식 저장소를 agb로 적은 관리 저장소이면, `agb agenda`와 `agb issue comment --status done`이 커밋했고 그 뒤 바뀌지 않은 기록 문서 중 서버에 없는 것을 올린다. 실패와 충돌은 경고로만 남기고 명령 결과는 바뀌지 않는다.
- 작업 위치에 저장소의 origin URL을 자격 증명 없이 남긴다.
- `agb issue comment --status done`은 이슈의 작업 위치 댓글에 남은 저장소와 브랜치로 현재 브랜치의 first-parent 이력에서 병합 커밋을 찾는다. 찾으면 참조 `commit:<sha>`를 붙이고 병합과 그 병합이 들인 커밋 목록을 댓글 끝에 붙인다.

### 웹 클라이언트

- 참조 입력의 안내 문구에 새 참조 종류를 더한다.

### 에이전트 스킬

- "지키는 것": 프로젝트 저장소의 코드, 커밋, 브랜치 이름, 태그, PR·MR에 agb 키와 맥락을 남기지 않는다.
- 착수할 때 작업 브랜치의 작업 위치를 남기고, 병합한 뒤 `--status done`으로 닫으면 병합 커밋이 이어진다.
- 팀 트래커와 팀 결정은 형식 있는 참조(`jira:`, `mr:`, `adr:`)로 붙인다.
- 기록 문서의 자동 등록과 후속 항목을 다루는 절차.

## v0.6.1 (2026-11-05)

### 서버와 API

- `GET /v1/agenda`의 사용자 차례에 `tasks`를 더한다. 라벨 `user-task`가 붙은 열린 이슈다.
- 라벨 `user-task` 이슈는 우선순위 큐와 현황의 다음 할 일·막힘에서 빠진다.

### CLI

- `agb agenda` 표의 사용자 차례에 사용자 할 일 개수와 목록을 보인다.

## v0.6.0 (2026-11-05)

### 서버와 API

- `GET /v1/agenda`: 프로젝트마다 사용자 차례(검토, 결정 필요, 미확인), 에이전트 할 일(진행 중, 다음 할 일), 대기(막힘, 외부 대기)를 묶는다. `project`로 여러 프로젝트를 주고, 없으면 활성 프로젝트 전부다.
- `GET /v1/digest`: `since`부터 `until`(기본 지금)까지 프로젝트별 활동 수, 댓글 수, 새 이슈, 상태 변경, 결정 요청, 등록된 기록 문서를 오래된 순으로 준다.
- 라벨 `external`이 붙은 이슈는 우선순위 큐와 현황의 다음 할 일·막힘에서 빠진다. 외부 대기를 대신하는 이슈로 쓰고, 그 이슈를 선행으로 건 이슈는 막힘에 보인다.

### CLI

- `agb agenda`(별칭 `agb next`), `agb digest --since <시각|날짜|3d·12h>`.
- `agb issue comment --status <S> [--reason]`: 상태를 바꾼 뒤 댓글을 단다.
- `agb issue comment --location [--repo <폴더>]`: 본문 끝에 호스트와 저장소별 브랜치, HEAD, 원격과의 차이, 커밋하지 않은 파일 이름, 워크트리를 붙인다. 파일 내용은 올리지 않는다.
- `agb issue get`: 키를 여러 개 받는다. 진행 중 이슈를 표로 보면 마지막 작업 위치를 함께 보이고, 다른 호스트의 기록이면 알린다.
- 전역 `--fields a,b`: JSON 출력에서 고른 필드만 남긴다.
- 모르는 명령이면 가까운 명령을 알린다. 별칭 `issue show`, `project status`.

### 에이전트 스킬

- 세션 시작과 마칠 때, 사용자 차례 모으기에 `agb agenda`를 쓴다. 시점 이후 변경은 `agb digest`로 본다.
- "외부를 기다릴 때" 절: `external` 이슈를 세우고 선행 이슈로 건다.
- 진행 중 이슈를 멈출 때 `--location` 댓글을 남기고, 이어받을 때 `issue get`의 마지막 작업 위치를 읽는다.
- 상태 변경과 결과 댓글은 `issue comment --status` 한 명령으로 한다.

## v0.5.0 (2026-11-05)

### CLI

- `agb skill show`: 바이너리에 내장된 `tool-agb` 스킬의 `SKILL.md`를 출력한다.
- `agb skill install`: 내장 스킬을 전역 스킬 폴더(기본 `~/.agents/skills`, `--dir`로 변경)의 `tool-agb`에 설치한다.
  - 설치된 파일이 내장 스킬과 같으면 "변경 없음"을 출력하고 아무것도 바꾸지 않는다.
  - 다르면 폴더를 내장 스킬로 바꾸고 이전과 새 agb 버전을 출력한다. 내장 스킬에 없는 파일은 지운다.
  - `tool-agb`가 링크(심볼릭 링크, 정션)이면 링크만 지우고 복사본을 둔다.
  - 설치한 버전을 `tool-agb/.version`에 남긴다.
- `agb issue ack`의 도움말: 에이전트가 대화 중인 사용자에게 이슈의 키, 제목, 내용을 보고했을 때도 쓸 수 있다.

### 에이전트 스킬

- 세션 시작 절차의 첫 단계가 `agb skill install`이다. 스킬을 CLI와 같은 릴리즈로 맞춘다.
- 설치 안내(`references/setup.md`)가 스킬을 원격에서 내려받는 대신 `agb skill install`을 쓴다.
- "사용자에게 말할 때" 절:
  - 이슈는 키와 제목, 하는 일 한 문장으로 가리킨다.
  - 웹 화면을 열어야 답할 수 있는 질문을 하지 않는다.
  - 웹에서 처리해 달라고 요청하지 않는다.
- 사용자 차례의 범위
  - 세션을 시작할 때는 묻지 않는다.
  - 최종 보고 전에는 그 세션이 다룬 이슈만 묻는다.
  - 사용자가 현황을 물으면 모두 묻는다.
- "결정을 미룰 때" 절: 사용자가 결정을 미루면 결정 필요 표시를 지운다. 대신 질문, 답, 이유, 다시 볼 조건을 댓글로 남기고 `P3`로 내린다.
- 사용자가 직접 해야 하는 일은 `review`로 두지 않는다. 라벨 `user-task`를 단 별도 이슈로 등록한다.

## v0.4.0 (2026-10-23)

### 서버와 API

- 기록 문서: 관리 저장소의 기록 문서(`history/`와 `archive/`에 직접 놓인 마크다운)를 프로젝트마다 원문 그대로 보존한다. 문서는 프로젝트 키와 파일명으로 구분하고, 프런트매터의 종류(`decision`, `incident`, `report`, `implementation`), 날짜, 제목, 태그를 함께 저장한다.
- `PUT /v1/projects/{key}/documents/{name}`: 새 문서면 201, 같은 내용이면 200이다. 같은 내용으로 위치(`history`, `archive`)만 바꿀 수 있다. 같은 이름에 다른 내용을 올리면 409(`immutable`)다.
- `GET /v1/projects/{key}/documents`(목록), `GET /v1/projects/{key}/documents/{name}`(단건과 원문), `GET /v1/documents`(여러 프로젝트에 걸친 검색).
  - 검색어(`q`)가 없으면 날짜 최신 순이다.
  - 검색어가 있으면 이름, 제목, 태그, 원문의 FTS5 관련도 순이고, 일치 부분을 담은 `snippet`을 붙인다.
  - `project`, `kind`, `location`으로 거른다.
- 스키마 버전 8(`document`, `document_fts` 테이블). 서버를 시작할 때 자동으로 마이그레이션한다.

### CLI

- `agb doc put`: 기록 문서 파일 하나를 등록한다.
- `agb doc sync`: 관리 저장소의 `history/`, `archive/`와 서버를 비교해 빠진 문서를 올리고 옮긴 문서의 위치를 맞춘다.
- `agb doc search`: 기록 문서를 관련도 순으로 찾는다.
- `agb doc get`: 문서 단건을 보고, `--content`로 원문만 출력한다.
- `agb issue ack`의 도움말: 에이전트는 사용자가 대화에서 확인했을 때만 쓴다.

### 웹 클라이언트

- 사이드바에 "기록" 메뉴를 더한다.
  - 목록은 날짜 최신 순이고 종류와 위치로 거른다. 프로젝트는 사이드바의 프로젝트 선택을 따른다.
  - 검색하면 관련도 순으로 바꾸고 일치한 말을 강조한다.
- 기록 문서 상세 화면은 프런트매터를 뺀 본문을 마크다운으로 보인다. 옆에 프로젝트, 종류, 날짜, 위치, 태그, 관련 이슈 링크, 파일명, 등록 정보를 둔다.

### 에이전트 스킬

- `tool-agb`에 기록 문서 절차를 더한다. 프로젝트의 "지식 저장소"가 agb이면 다음을 한다.
  - 기록 문서를 커밋한 뒤 `doc put`
  - 세션을 마칠 때 `doc sync`
  - 작업 전에 `doc search`
- "기록의 성격" 절: agb는 에이전트가 관리하는 트래커이고 사용자는 대화에서 승인만 한다.
  - 이슈, 댓글, 주제의 생성·수정·상태 변경과 이슈·프로젝트·주제의 삭제는 에이전트가 정한다.
  - 마일스톤 만들기·고치기·다시 열기·지우기와 검토 수락은 사용자 승인을 받는다.
  - 이슈가 모두 닫히고 릴리즈된 마일스톤은 에이전트가 닫는다.
- "사용자 차례" 절: 세션을 시작할 때와 최종 보고 전에 현황의 검토, 결정 대기, 미확인을 모아 질문 도구로 묻고, 답을 agb에 반영한다. 사용자가 대화에서 확인한 이슈는 에이전트가 확인 표시를 한다.
- 맞는 대주제가 없으면 대주제를 만든다.

## v0.3.0 (2026-10-21)

### 서버와 API

- 이슈를 등급 없이 만들면 서버가 등급을 정한다. 종류가 `idea`, `observation`이면 `P3`이고, 그 밖에는 요청한 행위자가 `user` 종류이면 `P1`, `agent` 종류이면 `P2`다. 이전에는 누구에게나 `P2`였다.
- 우선순위 큐와 현황의 `next`는 등급과 선행 이슈 완료 여부가 같으면 다음 순서로 정렬한다.
  - 열린 마일스톤에 속한 이슈 먼저. 목표일이 이른 마일스톤, 목표일이 없는 마일스톤, 만든 순서 차례다.
  - 열려 있는 다른 이슈를 많이 막고 있는 이슈 먼저
  - 생성 순서
- 현황의 `doing` 항목에 `holder`를 붙인다. `holder`는 그 이슈를 진행으로 옮긴 세션의 `actor`, `session_id`, `last_active_at`, `stale`이다.
  - `last_active_at`은 그 세션이 어느 이슈에든 남긴 마지막 활동 기록의 시각이다.
  - `stale`은 그 시각에서 2시간이 지났으면 `true`다.
  - 점유는 활동 기록에서 계산하며, 상태는 바꾸지 않는다.
- 스키마 버전 7. 서버를 시작할 때 열린 이슈(백로그, 진행, 검토)의 등급을 한 번 다시 매긴다.
  - `idea`, `observation`은 `P3`
  - 등급이 `P0`, `P1`이면 그대로 둔다.
  - 그 밖에는 만든 행위자가 `user` 종류이면 `P1`, `agent` 종류이면 `P2`
  - 닫힌 이슈는 바꾸지 않는다.
  - 이 변경은 버전, 수정 시각, 활동 기록을 남기지 않는다.

### CLI

- `agb project overview`의 `doing` 표에 `HOLDER`, `LAST_ACTIVE`, `STALE` 열을 더한다.
- `agb issue create`의 `--priority` 도움말에 등급 기본값 규칙을 적는다.

### 웹 클라이언트

- 현황의 진행 중 칸을 점유한 행위자별로 묶고, 묶음마다 마지막 활동 시각을 보인다. 마지막 활동에서 2시간이 지난 행위자에는 "멈춤" 뱃지를 붙인다.
- 새 이슈 대화상자에서 우선순위를 고르지 않으면 값을 보내지 않고 서버 기본값을 보여 준다. 사용자는 `P1`, 아이디어와 관측은 `P3`이다.

### 에이전트 스킬

- `tool-agb`에 설치와 접속 준비 문서 `references/setup.md`를 더한다. CLI와 스킬의 설치·갱신, 접속 설정, 접속 확인, 실패 처리, 최신 버전 확인을 다룬다. 스킬을 받을 때 이 파일도 함께 받는다.
- 우선순위를 고르는 조건표를 넣는다.
  - `P0`: 장애, 데이터 손실, 보안 결함이 있거나 작업을 막고 있다.
  - `P3`: 아이디어나 관측이거나, 사용자가 미뤘다.
  - `P1`: 사용자가 요청했다.
  - `P2`: 에이전트가 스스로 찾았다.
- 세션을 시작할 때 현황의 `holder`로 점유를 확인한다. 멈추지 않은 점유는 맡지 않는다. 멈춘 점유는 백로그로 되돌린 뒤 진행으로 옮겨 이어받고, 두 변경 모두 사유를 남긴다.

## v0.2.1 (2026-10-19)

### 웹 클라이언트

- 현황 화면의 좁은 칸에서 결정 필요 표시가 라벨과 겹치던 문제를 고친다. 표시를 제목 칸 밖에 두고, 좁은 칸의 이슈 행에서는 라벨을 보이지 않아 제목 자리를 남긴다.

## v0.2.0 (2026-10-19)

### 서버와 API

- 마일스톤: 프로젝트마다 출시나 목표 단위로 이슈를 묶는다. 이름, 설명, 목표일(`YYYY-MM-DD`), 상태(`open`, `closed`, `deleted`)를 가지며 닫으면 `closed_at`을 기록한다. 같은 프로젝트의 삭제되지 않은 마일스톤끼리 이름이 겹치면 409다.
- 마일스톤 진행(`progress`): 조회할 때 취소·삭제를 뺀 이슈 수(`total`)와 그중 완료 수(`done`)로 계산한다.
- `/v1/projects/{key}/milestones`(목록, 생성)와 `/v1/milestones/{id}`(단건, 수정, 소프트 삭제). 목록은 `status`(`open` 기본, `closed`, `deleted`, `all`)로 거르고 목표일 순으로 돌려준다.
- 이슈의 `milestone`(마일스톤 ID 또는 `null`)과 서버가 채우는 `milestone_name`, 이슈 목록의 `milestone` 필터(ID 쉼표 OR, `none`). 이슈의 마일스톤 변경은 활동 기록의 `changes.milestone`에 남는다.
- 스키마 버전 4(`milestone` 테이블, `issue.milestone_id`). 서버를 시작할 때 자동으로 마이그레이션한다. 마일스톤 변경도 백업 변경 감지에 포함한다.
- 행위자 토큰: 에이전트 행위자는 기기 승인으로 받은 행위자 토큰으로만 쓸 수 있다. 토큰은 행위자 하나에 묶이고, `X-Actor`가 토큰의 행위자와 다르면 403(`forbidden`, reason `actor_mismatch`)이다. 데이터베이스에는 SHA-256 해시만 남기고, 토큰 값은 발급 응답에서 한 번만 보인다. 요청 로그에 행위자 토큰으로 인증한 요청의 `token_id`가 더해진다.
- 공용 토큰(`AGB_TOKEN`)은 `user` 종류 행위자 전용이다. 공용 토큰으로 에이전트 행위자를 쓰던 기존 설정은 403이 되므로, 에이전트 도구마다 기기마다 기기 승인으로 행위자 토큰을 한 번 받아야 한다.
- 기기 승인(OAuth 2.0 Device Authorization Grant 방식): `POST /v1/device-authorizations`(인증 없음)로 요청을 만들고 `device_code`와 `user_code`를 받는다. 사용자 행위자가 `GET`, `PATCH /v1/device-authorizations/{user_code}`로 확인하고 승인하거나 거부한다. `POST /v1/tokens`(인증 없음)로 `device_code`를 행위자 토큰으로 교환한다. 요청은 서버 메모리에만 두고 600초 뒤 만료하며, 승인을 기다리는 요청이 20건이면 429다. 서버를 다시 시작하면 요청이 사라진다.
- 토큰 관리: `GET /v1/tokens`(`status` `active` 기본, `revoked`, `all`)와 `DELETE /v1/tokens/{id}`는 사용자 행위자만 부르고, `DELETE /v1/tokens/current`는 요청에 쓴 행위자 토큰을 폐기한다. 같은 행위자가 같은 기기에서 다시 로그인하면 이전 토큰을 폐기한다. 토큰의 `last_used_at`은 60초 이상 지났을 때만 갱신한다.
- 오류 코드 `forbidden`(403), `too_many_requests`(429), `authorization_pending`, `access_denied`, `expired_token`(400)과 conflict의 reason `not_pending`.
- 스키마 버전 5(`token` 테이블). 서버를 시작할 때 자동으로 마이그레이션한다. 토큰의 발급과 폐기는 백업 변경 감지에 포함하고, `last_used_at` 갱신만으로는 백업을 올리지 않는다.
- 웹 클라이언트 응답(파일, 클라이언트 경로, 404, 405)에 `X-Frame-Options: DENY`와 `Content-Security-Policy: frame-ancestors 'none'`을 붙인다. 다른 사이트가 기기 승인 화면을 프레임에 넣어 승인 버튼을 누르게 할 수 없다. `/v1` 응답은 바뀌지 않는다.
- 이슈 상태에서 할 일(`todo`)을 없앤다. 열린 상태는 백로그, 진행, 검토다. 우선순위 큐의 기본 상태와 현황의 다음 할 일은 백로그 중 선행 이슈가 모두 닫힌 이슈다.
- 이슈 종류에서 결정 대기(`decision`)를 없애고, 어느 이슈에나 붙는 결정 필요(`decision_needed`, 질문 1~500자 또는 `null`)를 더한다. 현황의 `decisions` 절은 결정 필요가 있는 열린 이슈다. 활동 기록에 `changes.decision_needed`가 남는다. 템플릿은 다섯 종류다.
- 확인된 이슈의 제목, 본문, 종류가 바뀌거나 상태가 검토에서 진행으로 돌아가면 서버가 같은 수정에서 확인 표시를 해제하고 활동 기록에 `changes.acknowledged`를 남긴다.
- 스키마 버전 6. 서버를 시작할 때 `issue` 표를 다시 만들어 `todo` 이슈를 백로그로, 결정 대기 이슈를 설계 종류로 옮기고 결정 필요에 제목을 넣는다. 이 이동은 활동 기록을 남기지 않는다.
- 목록 정렬에서 값이 같으면 ID로 가르고, 그 방향은 첫 정렬 필드를 따른다. 내림차순 정렬의 동률이 오래된 순으로 나오던 문제를 고친다.

### CLI

- 마일스톤 명령: `agb milestone list`, `get`, `create`, `update`, `close`, `reopen`, `delete`. 목록 표에 상태, 목표일, 진행(완료 수/전체 수와 비율)을 보인다.
- 이슈의 마일스톤 지정(`--milestone <ID|이름|none>`)을 `issue create`, `issue update`에 더하고, 같은 옵션으로 `issue list`, `search`를 거른다. 이름은 이슈 프로젝트의 마일스톤(삭제된 것 포함)에서 정확히 같은 이름을 찾고, 없거나 둘 이상이면 사용법 오류(종료 코드 2)다.
- 이슈 단건 표시에 마일스톤을 보이고, 마일스톤이 있는 이슈가 있으면 이슈 표에 `MILESTONE` 열을 더한다. 활동 기록 표시에서 `null` 값을 `-`로 보인다.
- `agb login`: 기기 승인으로 행위자 토큰을 받는다. 승인 요청을 만들어 승인 주소(`<서버 주소>/device?code=<코드>`)와 코드를 표준 오류에 보이고 브라우저로 연다(`--no-browser`를 붙이면 열지 않는다). 서버가 알려 준 간격으로 토큰 교환을 시도하고, 사용자가 웹에서 승인하면 받은 토큰을 설정 파일의 `tokens`에 행위자별로 저장한다. 거부되거나 시간이 지나면 종료 코드 1로 끝난다. 결과는 JSON(`actor`, `client_host`, `token_id`, `created_at`) 또는 한 줄 요약으로 내고, 토큰 값은 어떤 출력에도 쓰지 않는다.
- `agb logout`: 설정 파일에 저장된 행위자 토큰으로 서버에서 그 토큰을 폐기하고 설정 파일에서 지운다. 서버가 모르는 토큰(401)이면 로컬 토큰만 지우고, 그 밖의 오류에서는 로컬 토큰을 남긴다. 로컬 토큰이 없으면 사용법 오류(종료 코드 2)다.
- 토큰 선택 순서: `AGB_TOKEN` 환경변수, 설정 파일의 행위자별 토큰(`tokens`), 설정 파일의 공용 토큰(`token`) 순으로 고른다. 공용 토큰은 사용자 행위자 전용이므로 `agb config set-token` 도움말에 적고, 토큰이 하나도 없을 때의 오류는 `agb login --actor <ID>`를 안내한다.
- 오류 안내: 401에 `agb login --actor <ID>`로 다시 로그인하라는 안내를, 403 `actor_mismatch`에 이 행위자의 토큰이 없거나 다른 행위자의 토큰이라는 안내를 더한다. JSON 출력은 서버 응답 그대로다.
- `agb config show`가 토큰이 저장된 행위자의 이름을 보인다(`actor_tokens`). 토큰 값은 보이지 않고, `token_set`은 공용 토큰의 저장 여부 그대로다.
- 배열 필드(`--add-label`, `--add-ref` 등)를 바꾸는 `issue update`가 응답을 압축하는 프록시 뒤의 서버에서 400으로 실패하던 문제를 고친다. `If-Match`를 응답의 `ETag` 헤더 대신 이슈 본문의 `version`으로 만든다. 프록시가 압축하면서 `ETag`를 약한 형식(`W/"3"`)으로 바꾸기 때문이다.
- 도움말에서 `todo` 상태와 `decision` 종류를 지우고, `agb queue`의 기본 상태를 백로그로 적는다.
- `agb issue create`, `agb issue update`에 `--decision-needed <질문|none>`을 더한다. `none`은 질문을 지운다. 빈 값은 사용법 오류(종료 코드 2)다.
- 이슈 단건 표시에 `결정 필요` 줄을, 이슈 표(목록, 검색, 큐, 보드, 현황)에 결정 필요가 있는 이슈가 있으면 마지막 열 `DECISION`을 더한다.

### 웹 클라이언트

- 마일스톤 화면(사이드바 메뉴, 단축키 `5`): 프로젝트의 마일스톤을 열림, 닫힘, 전체로 보고 이름, 목표일, 상태, 진행 막대(완료/대상, 퍼센트)를 확인한다. 같은 화면에서 만들기, 이름·설명·목표일 수정, 닫기와 다시 열기, 삭제를 하고, 행을 누르면 그 마일스톤의 이슈 목록으로 이동한다.
- 이슈 상세와 이슈 작성에서 마일스톤을 고르고, 이슈 목록에 마일스톤 필터(마일스톤 없음 포함)를 쓴다. 이슈 상세의 활동 기록에서 마일스톤 변경이 이름으로 보인다.
- 기기 승인 화면(`/device`, 사이드바 메뉴 없음): CLI가 여는 주소 `/device?code=<코드>`에서 요청의 코드, 행위자, 기기, 요청 시각, 만료까지 남은 시간, 상태를 확인하고 승인하거나 거부한다. 주소의 코드는 입력 칸에 채워 조회만 하며, 승인과 거부는 버튼을 눌렀을 때만 일어난다. 코드를 직접 입력해 조회할 수도 있고, 대소문자, 하이픈, 공백은 가리지 않는다.
- 접속 토큰 화면(사이드바 메뉴, 단축키 없음): 기기 승인으로 발급한 행위자 토큰을 활성(기본), 폐기됨, 전체로 보고 행위자, 기기, 발급 시각, 발급자, 마지막 사용, 폐기 시각과 폐기자를 확인한다. 활성 토큰은 확인 대화상자를 거쳐 폐기하며, 폐기한 기기의 CLI는 다시 로그인해야 한다.
- 상태와 종류 목록에서 할 일과 결정 대기를 지운다. 보드 기본 열은 백로그, 진행, 검토, 완료다.
- 결정 필요: 이슈 상세의 속성 맨 위에서 질문을 보고 쓰고 지운다. 새 이슈 대화상자에 선택 입력을 둔다. 보드 카드와 이슈 목록 행에 "결정 필요" 뱃지를 붙인다. 현황의 "결정 대기" 칸 이름을 "결정 필요"로 바꾼다.
- 활동 기록에서 결정 필요 변경과 서버의 확인 해제를 보인다. 스키마 버전 6 전의 기록에 남은 `todo`, `decision`은 옛 이름(할 일, 결정 대기)으로 보인다.

### 에이전트 스킬

- 스킬 이름을 `tool-agb`로 바꾸고 경로를 `skills/agent-board/`에서 `skills/tool-agb/`로 옮긴다. 전역 스킬 폴더에도 `tool-agb/SKILL.md`로 둔다.
- 이슈 등록 절차에 마일스톤 선택 단계를 더한다. 에이전트는 `agb milestone list -p <KEY>`의 열린 마일스톤에만 이슈를 배정한다. 마일스톤을 새로 만들거나 고치거나 닫거나 지우지 않고, 필요하면 최종 보고에 제안한다.
- 접속과 로그인 절을 더한다. 에이전트는 자기 행위자의 토큰으로만 접속하고, 공용 토큰과 다른 행위자의 토큰을 쓰지 않으며 설정 파일의 토큰 값을 읽거나 출력하지 않는다. 401, 403 `actor_mismatch`, "토큰이 없습니다" 오류가 나면 `agb --actor <자기 ID> login`을 백그라운드로 실행하고, 표준 오류의 승인 주소와 코드를 사용자에게 알리고 승인을 기다린다. 승인 전에는 그 세션의 기록을 최종 보고에 모은다.
- 이슈 생명주기 규칙을 더한다. 백로그에서 바로 진행으로 옮기고, 검토는 사용자가 할 일(화면 확인, 승인이 필요한 다음 단계, 합의와 달라진 결과)이 남았을 때만 쓴다. 결정 필요 표시가 있는 이슈는 착수할 때 사용자에게 질문 도구로 묻고, 답을 이슈 댓글과 반영한 명세 문서 참조로 남긴 뒤 표시를 지운다.
- 프로젝트 키를 프로젝트 `AGENTS.md`의 "이슈 추적" 칸에서 읽고, 그 칸이 agb가 아니면 스킬을 쓰지 않는다. 등록할 목록을 agb 종류와 결정 필요 표시로 옮기는 대응표를 둔다.
- 결정 대기 템플릿을 지우고, 설계 템플릿의 완료 조건을 "정한 내용이 명세나 원칙 문서에 반영되고 참조로 연결된다"로 바꾼다.

## v0.1.1 (2026-10-18)

### 서버와 API

- S3 호환 오브젝트 저장소(Cloudflare R2) 백업 어댑터. `AGB_BACKUP_*`를 설정하면 서버 시작 직후와 이후 1시간마다(바뀐 것이 있을 때) 데이터베이스 스냅샷을 올리고, 보관 기간이 지난 스냅샷을 지운다.

### 배포

- 백업 설정과 백업에서 복원하는 절차(`deploy/README.md`)

## v0.1.0 (2026-10-18)

첫 버전이다. 에이전트가 CLI와 REST API로 프로젝트의 할 일과 진행 상황을 기록하고, 사용자가 웹 화면으로 보는 트래커다.

### 서버와 API

- `/v1` 아래의 REST API: 프로젝트, 이슈, 댓글, 활동 기록, 보드, 우선순위 큐, 프로젝트 현황, 라벨, 전문 검색, 행위자
- 공용 토큰 인증과 행위자·세션 ID·클라이언트 호스트 추적 헤더. 규칙을 어긴 요청은 거부하고 모든 요청을 로그로 남긴다.
- 이슈: 프로젝트 키 기반 키(`AGB-1`), 종류, 상태, 우선순위, 라벨, 상위·선행 이슈, 참조, 재검토 조건. JSON Merge Patch 수정과 `If-Match` 낙관적 잠금, 선행 이슈 순환 거부, 소프트 삭제
- 우선순위 큐: 우선순위, 선행 이슈 완료 여부, 생성 순서로 다음 할 일을 정한다.
- 댓글의 한 줄 요약(`summary`, 1~30자)
- 대주제와 주제 두 단계의 주제 목록과 이슈의 주제
- 상태 변경 사유: 취소와 삭제는 필수, 그 밖에는 기본 메시지
- 사용자 확인 표시: 에이전트가 만든 이슈는 미확인으로 시작하며 작업 흐름에는 영향이 없다. 현황의 미확인 목록
- 이슈 종류별 본문 템플릿 조회와 에이전트 요청의 템플릿 제목 검사
- 덧붙이기만 하는 활동 기록. 변경된 필드의 이전 값과 새 값을 남긴다.
- SQLite 단일 파일 저장소, 스키마 버전 관리와 자동 마이그레이션, FTS5 전문 검색
- `AGB_WEB_DIR`로 웹 클라이언트 빌드를 같은 주소에서 서빙

### CLI

- 서버와 같은 바이너리 `agb`. `agb serve`로 서버를 띄운다.
- 프로젝트, 이슈, 댓글, 활동, 보드, 큐, 라벨, 현황, 주제, 템플릿 명령과 설정 파일 관리
- 이슈 확인 표시(`ack`, `unack`), 상태 변경 사유(`--reason`), 주제 지정(`--topic`)
- 터미널에서는 표, 파이프에서는 JSON 출력. 종료 코드로 성공, API 오류, 사용법 오류를 구분한다.

### 웹 클라이언트

- 현황, 보드, 이슈 목록, 활동, 로그인 화면
- 현황 화면: 분포, 요약, 확인할 항목(결정 대기, 검토, 막힘, 미확인), 흐름(진행 중, 다음 할 일, 최근 활동)을 한 화면에 보인다. 최근 활동은 한 줄 행이다.
- 주제 관리, 이슈의 주제 선택과 주제 필터, 미확인 필터와 일괄 확인, 취소·삭제 사유 입력
- 이슈 작성의 템플릿 모드와 마크다운 모드
- 이슈를 보던 화면 위의 오른쪽 패널로 연다. 이슈 등록, 수정, 상태 변경, 댓글, 보드 끌어 놓기
- 인스턴스와 프로젝트 전환, 3초 주기 갱신과 변경 강조, 마크다운 sanitize

### 에이전트 스킬

- `skills/agent-board/SKILL.md`: 세션 시작, 등록, 착수, 진행, 마침 단계의 CLI 사용법
- 이슈 종류별 제목 규칙과 본문 템플릿, 댓글 요약 작성 규칙
- 주제 선택, 상태 변경 사유, 사용자 확인 표시 규칙

### 배포

- 웹 빌드를 포함한 다단계 Docker 이미지
- 운영 Compose 구성과 클러스터 라우팅 매니페스트(`deploy/`)
- `main` 푸시 시 테스트, arm64 이미지 빌드(GHCR), 배포, 헬스 확인을 하는 GitHub Actions 워크플로
