# agent-board

agent-board(`agb`)는 사용자 한 사람과 그 사용자의 AI 코딩 에이전트들이 여러 기기와 세션에 걸쳐 같은 맥락으로 일하게 하는 지식 저장소입니다. 이슈, 결정, 기록 문서를 한곳에 남기고 한 번에 찾습니다. 이슈 트래커는 이 저장소에 지식을 쌓는 쓰기 경로입니다.

- 에이전트는 CLI(`agb`)와 HTTP API로 이슈를 만들고 옮기며, 결정과 발견을 댓글과 기록 문서로 남깁니다.
- 사용자는 에이전트와의 대화에서 결정하고 승인합니다. 웹 화면은 현황을 읽고 필요할 때 직접 고치는 곳입니다.
- 서버, CLI, 웹 클라이언트, 에이전트용 사용 절차(스킬)가 한 저장소에 있고, 서버와 CLI는 같은 Go 바이너리입니다.

화면 문구, CLI 도움말, 오류 메시지는 한국어입니다.

## 무엇을 하는가

- 프로젝트별로 이슈를 만들고 상태(백로그, 진행, 검토, 완료, 취소, 삭제)를 옮기며, 댓글과 변경 이력을 남깁니다.
- 모든 쓰기에 행위자(사용자 또는 에이전트), 세션 ID, 기기 이름을 남깁니다. 이슈 점유(`issue_claim`)를 저장해 어느 세션이 어떤 이슈를 맡고 있는지(`holder`)와 만료 여부(`stale`)를 관리합니다. 점유는 점유 세션의 마지막 호출에서 30분(대기 상태에서는 24시간) 동안 유효하고, 유효한 점유가 있는 이슈는 다른 에이전트 세션의 점유·상태 변경을 409로 막으며 만료된 점유는 바로 이어받을 수 있습니다(점유가 없는 진행 이슈는 활동 기록으로 대체 계산).
- 인증된 요청의 행위자와 세션 ID를 세션으로 자동 등록하고 마지막 호출 시각(1분 단위)을 갱신합니다. 마지막 호출에서 30분이 지나면 멈춤(`stale`)으로 표시하며, 부모·자식 세션 관계와 역할·이슈·작업 위치(`location`)·대기 상태(`waiting_approval`, `waiting_input`, `waiting_external`)를 남깁니다(`agb session`). 같은 저장소·브랜치(원격 URL 정규화 기준, 원격이 없으면 호스트·워크트리·브랜치 기준)를 쓰는 활성 또는 대기 유효 세션은 읽을 때 `location_conflicts`로 계산해 알립니다(`agb issue comment --location`도 현재 세션의 작업 위치를 함께 갱신하고 충돌 시 경고합니다). 대기 중인 세션이 다음 쓰기 요청을 성공시키면 대기 상태는 자동으로 풀립니다. 맥락의 단위는 여전히 이슈입니다.
- 사용자가 답할 것(검토 대기, 결정이 필요한 질문과 그 이슈를 기다리는 활성 대기 세션 `decisions.items[].waiting_sessions`, 검증 필요 이슈, 사용자가 직접 할 일, 대기 세션)과 에이전트가 집어 갈 다음 작업(우선순위 큐)을 나눠 보여 줍니다(`agb agenda`, `agb project overview`).
- 결정, 사고, 보고 같은 마크다운 기록 문서를 원문 그대로 보관합니다. 올린 원문은 고칠 수 없고, 아카이브 표시와 문서 사이의 관계(대체, 관련, 이슈 연결)만 바꿀 수 있습니다.
- 이슈, 댓글, 스펙, 기록 문서를 키워드(PGroonga / SQLite FTS5)와 의미(pgvector / 임베딩 API) 하이브리드 검색으로 찾고, 연결된 이웃을 한 번에 가져옵니다(`agb context`, `agb recall`, `agb graph`). 개인 지식 베이스(`personal`, `--user` 필수)는 기본 프로젝트 목록과 미지정 검색에서 격리됩니다.
- 다른 세션이나 기기에 짧은 맥락을 넘기는 만료형 메시지 공간을 둡니다(`agb msg`). `--to` 라벨, 특정 세션(`--to-session`), 역할(`--to-role`), 이슈(`--issue`), 답장(`--reply-to`)을 지정할 수 있고, 세션 지정 메시지는 해당 세션의 기본·미확인 목록과 세션 시작 훅에만 나타납니다. 한 메시지를 여러 쪽이 읽을 수 있고, 읽은 쪽은 처리한 뒤 자기 이름으로 확인 표시를 남겨 확인하지 않은 메시지만 받아 봅니다.
- 모든 도메인 쓰기를 단조 증가하는 통합 이벤트 스트림으로 저장하고, 조회(`GET /v1/events`)와 SSE 구독(`GET /v1/events/stream`, `agb watch`)을 제공합니다.

## 설계 원칙

- API가 먼저입니다. CLI와 웹은 같은 REST API를 쓰는 클라이언트이고, 업무 규칙은 서버에만 있습니다.
- 서버가 데이터를 단독으로 소유합니다. 운영 주 저장소는 PostgreSQL 17(`pgvector`, `PGroonga`)이며, SQLite 단독 모드(`--local` 또는 `AGB_DATABASE_URL` 미지정)는 레거시 호환 모드로 제공합니다. 여러 기기는 API로만 접근합니다.
- 기록은 지우지 않습니다. 이슈, 프로젝트, 주제, 마일스톤의 변경은 행위자, 세션, 기기, 시각, 바뀐 필드의 이전 값과 함께 남습니다. 문서의 아카이브와 관계 변경도 같은 방식으로 남고, 메시지 삭제는 삭제한 행위자와 시각만 남깁니다. 이슈, 프로젝트, 주제, 마일스톤의 삭제는 행을 지우지 않는 상태 변경이라 다른 상태로 되돌릴 수 있습니다. 메시지는 행을 지우지 않지만, 짧게 사는 만료형 데이터라 변경의 이전 값을 남기지 않고 삭제를 되돌리는 경로도 두지 않습니다. 이 두 가지가 보존 원칙의 예외입니다. 지운 메시지와 기간이 지난 메시지는 기본 목록에서만 빠지고, `agb msg list --all`과 `agb msg get`으로 볼 수 있습니다. 메시지의 확인 표시(`agb msg ack`)는 읽은 쪽 이름마다 한 번 남기고 고치거나 지우지 않으며, 메시지를 지우지도 않습니다.
- 데이터를 주고, 판단은 하지 않습니다. agb는 저장하고 꺼내 줍니다. 반복되는 문제를 규칙으로 올릴지 같은 판단은 읽는 쪽(사용자나 에이전트)이 합니다.
- 외부 도구가 아는 상태는 저장하지 않습니다. git 브랜치, 커밋, PR은 참조(`refs`)로만 가리킵니다.
- 규범은 저장소에 둡니다. 에이전트가 따를 규칙과 명세는 각 프로젝트의 git 저장소가 정본이고, agb에는 선례와 근거가 되는 기록만 모읍니다.
- 어떤 프로젝트에도 의존하지 않습니다. 문서 형식과 메타데이터는 agb가 정하고, 맞지 않는 입력은 거절합니다.

## 하지 않는 것

- 세션 안의 작업 큐(에이전트 도구의 할 일 목록)를 대신하지 않습니다.
- 다른 팀 트래커와 동기화하지 않습니다.
- 담당자 지정, 사이클(스프린트), 알림, 모바일 화면을 두지 않습니다.

## 핵심 개념과 데이터 모델

운영 주 저장소는 PostgreSQL 17(`AGB_DATABASE_URL`, `internal/store/pg/migrations/`)이며, `AGB_DATABASE_URL`을 비우면 단일 SQLite 파일(`<AGB_DATA_DIR>/agb.db`, `internal/store/migrations/`) 호환 모드로 동작합니다. 서버가 시작할 때 빠진 마이그레이션을 순서대로 적용합니다.

| 엔티티 | 주요 필드 | 상태 | 관계 |
|---|---|---|---|
| 행위자 (actor) | `id`(`^[a-z0-9]{1,32}$`), `kind`(`user`/`agent`) | 활성, 비활성. 환경변수·API 등록 또는 첫 요청 시 `agent` 자동 등록 | 모든 쓰기의 `created_by`, `updated_by` |
| 프로젝트 (project) | `key`(`^[A-Z][A-Z0-9]{1,9}$`), `name` | `active`, `archived`, `deleted` | 이슈, 주제, 마일스톤, 문서, 메시지를 가짐 |
| 주제 (topic) | `name`, `parent`, `path`(`대주제/주제`) | `active`, `deleted` | 프로젝트 안 두 단계 분류. 이슈가 하나를 가리킴 |
| 마일스톤 (milestone) | `name`, `description`, `target_date`, `progress` | `open`, `closed`, `deleted` | 이슈가 하나를 가리킴. 진행률은 읽을 때 계산 |
| 이슈 (issue) | `key`(`APP-12` 형식), `title`, `body`, `type`, `priority`, `labels`, `refs`, `decision_needed`, `recheck_condition`, `version` | `backlog`, `doing`, `review`, `done`, `cancelled`, `deleted` | 상위 이슈(`parent`), 선행 이슈(`depends_on`), 참조(`refs`), 주제, 마일스톤 |
| 이슈 점유 (issue_claim) | `issue`, `actor`, `session_id`, `claimed_at`, `released_at`, `outcome`, `reason`, `active` | 활성·만료(계산값), 해제(`done`/`abandoned`/`expired`/`taken_over`) | 이슈 하나당 미해제 점유는 최대 하나. 점유 세션의 마지막 호출(30분)·대기 상태(24시간)로 유효성을 판정 |
| 활동 (activity) | `kind`(`created`/`updated`/`commented`), `changes`, `summary`, `comment_kind`, `body` | 추가만 함 | 이슈 하나에 속함. 댓글도 활동 행 |
| 기록 문서 (document) | `name`, `kind`, `date`, `title`, `tags`, `archived`, `imported`, `sha256`, 원문 | `current`, `superseded`, `archived`(계산값) | `supersedes`, `related`(문서), `about`(이슈) |
| 메시지 (message) | `to`, `to_session`, `to_role`, `issue`, `reply_to`, `reply_count`, `replies`, `title`, `body`, `expires_at`, `reads`(읽은 쪽별 확인 표시) | `active`, `expired`, `deleted` | 프로젝트에 속함. 세션·이슈·상위 메시지를 가리킬 수 있음 |
| 토큰 (token) | `actor`, `client_host`, `last_used_at`, `revoked_at` | 활성, 폐기 | 발급된 접속 토큰. 단일 토큰으로 여러 `X-Actor` 공유 가능 |
| 세션 (session) | `actor`, `session_id`, `named`, `first_seen_at`, `last_seen_at`, `last_host`, `last_project`, `parent`, `role`, `issue`, `location`, `location_conflicts`(계산값), `state`, `state_reason`, `state_at`, `stale` | 활성, 멈춤(계산값), 대기(`waiting_approval`/`waiting_input`/`waiting_external`) | 행위자 하나에 속함. 부모 세션과 이슈를 가리킴 |
| 이벤트 (event) | `id`, `at`, `project`, `kind`, `subject`, `actor`, `session_id`, `data` | 추가만 함 | 프로젝트에 속하거나(`project`), 프로젝트 무관(`null`, 세션 이벤트) |
| 임베딩, 유사 문서 | 청크별 벡터, 문서 쌍과 점수 | 파생 데이터 | 의미 검색과 `similar` 그래프 간선 |

### 이슈

- 종류: `feature`, `bug`, `design`, `idea`, `observation`. `observation`은 다시 볼 조건(`recheck_condition`)이 필수입니다.
- 종류, 상태, 결정 필요, 사용자 검증은 서로 독립된 네 축입니다.
  - 결정 필요(`decision_needed`): 사용자의 답을 기다리는 질문 한 문장입니다. 현황과 아젠다의 `decisions.items[].waiting_sessions`에는 그 이슈를 점유 중이거나 지정한 활성 대기 세션(대기 상태 설정 후 24시간 이내)이 함께 붙습니다.
  - 사용자 검증(`verification_state`): 기본값은 `none`이며, 화면·사용감·실기기 확인처럼 사용자가 직접 확인해야 하는 항목만 선택적으로 `pending`과 검증 메모(`verification_note`)를 붙입니다. 코드·테스트·조사 항목은 기본값 `none`으로 둡니다. 검증 완료(`verified`)는 `agb issue verify`로 기록하며, 이후 이슈를 수정해도 자동으로 되돌아가지 않습니다. 취소·삭제되지 않은 `pending` 항목이 남아 있으면 마일스톤을 닫을 수 없고(`409 unverified_issues`), `agb release check`가 종료 코드 1로 알립니다.
- 우선순위: `P0`~`P3`. 지정하지 않으면 `bug`는 P1, `idea`와 `observation`은 P3, 나머지는 P2입니다. P0(장애, 데이터 손실, 보안 결함)은 서버가 자동으로 매기지 않습니다.
- 에이전트가 만드는 이슈는 본문이 종류별 템플릿(`agb template show <종류>`)의 `##` 제목을 순서대로 모두 갖춰야 합니다.
- `cancelled`와 `deleted`로 바꿀 때는 사유가 필수입니다. 삭제는 상태 변경이며 다른 상태로 되돌릴 수 있습니다.
- 수정은 JSON Merge Patch이고, `ETag`/`If-Match`로 동시 수정을 막습니다(불일치 시 412).
- 30일 넘게 활동이 없는 열린 이슈는 읽을 때 `dormant`로 표시합니다. 저장하지 않으며 자동으로 닫지 않습니다.
- 라벨 `external`은 외부를 기다리는 이슈(선행 이슈로 걸어 대기를 표현), `user-task`는 사용자가 직접 할 일입니다. 둘 다 에이전트 큐에 나오지 않습니다.
- 댓글에는 종류(`decision`, `finding`, `lesson`)와 한 줄 요약을 붙일 수 있습니다. 종류가 없는 댓글은 진행 기록입니다.
- 참조 종류: `repo`, `file`, `url`, `pr`, `issue`, `doc`, `commit`, `jira`, `mr`, `adr`. `issue:`와 `doc:` 참조는 대상이 없으면 거절합니다.

### 기록 문서

- 일반 문서는 이름이 `yyyy-mm-dd-HHMM-<종류>-<slug>.md`이고 `title`이 필수입니다. 가져온 문서(`imported`)는 저장소 기준 상대 경로를 이름으로 씁니다.
- 종류는 형식(`^[a-z][a-z0-9_]*$`, 32자 이하)만 검사합니다. 어떤 종류를 쓸지는 문서를 올리는 저장소가 정합니다.
- 같은 이름에 다른 원문을 올리면 409(`immutable`)로 거절합니다. 2MiB를 넘는 문서(스펙·기록 포함)와 `_`로 시작하거나 `.example.md`로 끝나는 서식 파일은 받지 않습니다.
- 개인 지식 베이스(`personal`) 스코프에 스펙·기록·문서를 저장하거나 조회할 때는 명시적 `--user <ID>`(HTTP `X-User`)가 필요합니다. 기본 프로젝트 목록과 미지정 검색에서는 격리되며, 이슈·에픽·마일스톤·메시지 같은 동적 트래커 쓰기는 `422 project_scope_required`로 차단합니다.
- 상태는 저장하지 않고 계산합니다. 아카이브 표시가 있으면 `archived`, 다른 문서의 `supersedes`가 가리키면 `superseded`, 아니면 `current`입니다.
- 어떤 저장소의 어떤 파일을 올릴지는 그 저장소 최상위의 `.agb.json`이 정합니다. 이 파일은 CLI만 읽고 서버는 모릅니다. 형식은 `agb help repo-config`에 있습니다.

### 메시지

- `--to`는 받는 쪽을 가리키는 자유 라벨 관례로, 에이전트 이름(`codex`), 역할·자리(`reviewer`, `desk`)처럼 공백 없는 1~64자 문자열을 씁니다. `--to` 필터와 확인 표시(`agb msg ack`, `--unread`, `--as`)의 이름 비교는 영문 대소문자를 구분하지 않으며, 처음 저장한 원문 표기는 유지됩니다.
- 특정 세션(`--to-session <행위자/세션>`), 대상 역할(`--to-role`: `main`, `subagent`, `runner`), 같은 프로젝트 이슈(`--issue <KEY>`), 같은 프로젝트 메시지에 대한 답장(`--reply-to <ID>`)을 지정할 수 있습니다. 대상 세션이 아직 서버에 등록되지 않았더라도 선언된 행위자이면 보낼 수 있고, 만료·삭제된 같은 프로젝트 메시지에도 답장할 수 있습니다.
- `to_session`이 지정된 메시지는 해당 세션(`X-Actor`와 `X-Session-Id`)의 기본 목록과 `--unread` 목록(및 세션 시작 훅)에만 나오고 다른 세션에서는 가려집니다. `to_session`이 없는 브로드캐스트 메시지는 모든 세션에 나오며, `--all`이나 `--to-session` 필터로는 모든 대상을 조회할 수 있습니다.
- `GET /v1/messages/{id}`와 `agb msg get <ID>`는 직계 답장을 시간 오름차순(`replies`)으로 함께 반환하고, 목록과 단건 응답 모두 `reply_count`를 포함합니다.

### 인증

- 인증 모드(`AGB_AUTH_MODE`, 기본 `required`):
  - `required`(원격·운영 기본): 웹(패스키·1회용 링크·장기 세션 쿠키)과 API(`Authorization: Bearer` 토큰 또는 웹 세션 쿠키) 외부 경계에서 인증을 요구합니다.
  - `none`(로컬 실행, 루트 `compose.yaml` 기본): 로그인·개통 링크·토큰 없이 웹과 CLI에서 바로 접속할 수 있습니다. 반드시 루프백(`127.0.0.1`) 등 외부에 노출되지 않는 로컬 환경에서만 사용합니다.
- 웹 사용자 인증(내장): `AGB_AUTH_MODE=required` 환경에서 패스키(WebAuthn), 1회용 개통·로그인·초대 링크(`agbl_` 접두어, `/?login=<코드>`), `HttpOnly` 장기 세션 쿠키(`agb_session`, 90일 유효·잔여 60일 미만 시 자동 연장)로 동작합니다.
  - 서버를 처음 실행해 등록된 패스키와 활성 웹 세션이 없으면, 서버가 표준 오류에 1회용 개통 링크(24시간 유효)를 출력합니다. 브라우저로 열어 진입한 뒤 패스키를 등록하면 다음부터 패스키로 바로 로그인할 수 있습니다.
  - `agb serve --local` 로컬 서버와 `AGB_AUTH_MODE=none` 서버는 별도 로그인이나 개통 링크 없이 바로 웹 화면에 진입합니다.
  - 추가 기기 로그인이나 다른 사용자 초대 링크는 `agb auth link [--for <사용자ID>] [--ttl <기간>]`으로 발급하고, `agb web`으로 현재 접속 대상의 웹 화면을 브라우저로 바로 열 수 있습니다.
- API 토큰(`AGB_TOKEN`, `agb auth token`, `agb login`):
  - 공용 토큰(`AGB_TOKEN`, 선택, 지정 시 32자 이상)이나 직접 발급 토큰(`POST /v1/auth/tokens` / `agb auth token`), 기기 승인 토큰(`agb login`, 코드 8자·10분 유효, `/device` 승인) 모두 `agb_` 접두어 또는 공용 Bearer 토큰으로 API에 접근할 수 있습니다. 서버는 발급 토큰의 해시만 저장합니다.
  - 인증을 통과한 단일 토큰 하나로 여러 `--actor`/`X-Actor` 명의를 함께 쓸 수 있으며, 에이전트마다 개별 로그인하거나 별도 토큰을 발급할 필요가 없습니다. `POST /v1/actors`, `GET /v1/tokens` 같은 관리 경로도 발급된 토큰으로 호출할 수 있습니다.
- 파라미터 기반 명의 분리와 자동 등록:
  - 요청은 `X-Actor`, `X-Session-Id`, `X-Client-Host` 헤더(및 선택적 `X-User`)로 행위자·세션·기기를 분리해 기록합니다. 예외로 `GET /v1/actors`는 `X-Actor` 없이 부를 수 있고, 웹 세션 쿠키 인증 요청은 `X-Actor`를 생략하면 세션의 사용자 행위자로 해석됩니다.
  - 유효한 형식(`^[a-z0-9]{1,32}$`)의 미등록 행위자 ID는 첫 API 요청 시 `kind=agent`, `active=true`로 자동 등록되므로 사전에 행위자를 등록할 필요가 없습니다. 명시적으로 비활성화한 행위자만 `403`(`actor_inactive`)으로 차단됩니다.

## 구성 요소

```
cmd/agb/          진입점. "agb serve"는 서버, 그 밖의 명령은 HTTP 클라이언트
internal/config   AGB_* 환경변수 읽기와 검증
internal/server   설정, 저장소, HTTP 핸들러, 백그라운드 작업(백업, 임베딩) 연결
internal/api      라우팅, 인증, 추적 헤더 검사, 요청 로그, 지표, 웹 정적 파일 제공
internal/store    SQLite 저장소. 키 발급, 순환 검사, 버전 증가, 활동 기록 같은 트랜잭션 규칙
internal/model    도메인 객체, 열거형, 필드 검증. 저장소와 HTTP에 의존하지 않음
internal/client   CLI가 쓰는 HTTP 클라이언트
internal/cli      CLI 명령. 서버를 호출하고 출력을 만듦. 업무 규칙은 서버에 있고, 저장소 설정(`.agb.json`) 처리, 문서 검사, 병합 커밋 탐색 같은 클라이언트 쪽 일을 맡음
internal/embed    OpenAI 호환 임베딩 API 호출, 청크 분할, 메모리 색인, 유사 문서 계산
internal/backup   DB 스냅샷을 gzip으로 압축해 S3 호환 저장소에 주기적으로 올리고 보존 기간이 지난 것을 지움
skills/tool-agb   에이전트용 사용 절차(SKILL.md). 바이너리에 내장되어 "agb skill install"로 설치됨
plugin/           Claude Code 플러그인. 훅 설정만 담고, 훅은 "agb hook ..."을 부름
.claude-plugin/   이 저장소를 Claude Code 마켓플레이스로 등록하게 하는 목록(marketplace.json)
web/              React 19 + Vite + TanStack Query 웹 클라이언트
e2e/              실행 중인 서버에 대고 도는 종단 테스트(빌드 태그 e2e)
deploy/           운영 Docker Compose 구성과 배포 절차
k8s/              Kubernetes와 Argo CD 매니페스트
```

- CLI는 서버와 HTTP로만 통신합니다.
- 웹 빌드 결과를 `AGB_WEB_DIR`로 지정하면 서버가 같은 주소에서 제공합니다. `/v1` 밖의 경로는 정적 파일로 나가고, `/v1`만 인증을 거칩니다.
- 스킬 문서는 CLI 바이너리에 내장되어 CLI와 같은 판의 사용 절차가 함께 배포됩니다. `agb skill check`는 CLI 판을 서버의 `release`와, 설치된 스킬을 내장 스킬과 비교합니다.
- 백업과 임베딩은 서버 프로세스 안의 백그라운드 작업이며 설정이 없으면 꺼집니다.

## 설치와 실행

### 요구 사항

- Go 1.26 이상 (`go.mod`)
- 웹 클라이언트를 빌드하려면 Node 22와 pnpm 11
- cgo 없는 SQLite 드라이버(`modernc.org/sqlite`)를 쓰므로 데이터베이스를 따로 설치하지 않습니다.

### 설치

모듈 경로로 바로 설치합니다.

```bash
go install -trimpath -ldflags "-X main.version=<버전>" github.com/wsk0715/agent-board/cmd/agb@main
agb version
```

- 실행 파일은 `$GOBIN`(기본값 `$(go env GOPATH)/bin`)에 생깁니다. 이 폴더를 `PATH`에 추가합니다.
- 모듈 경로 `github.com/wsk0715/agent-board`는 이 저장소의 이전 주소입니다. GitHub이 이 주소를 `abyss-works/agent-board`로 연결하므로 그대로 설치할 수 있습니다.
- `main`은 릴리즈 브랜치이므로 `<버전>`에는 `CHANGELOG.md`에서 가장 위에 있는 `vX.Y.Z` 제목의 릴리즈 이름을 넣습니다.

저장소를 받아 직접 빌드할 수도 있습니다.

```bash
git clone --branch main https://github.com/abyss-works/agent-board.git
cd agent-board
go build -o agb ./cmd/agb
# 버전 문자열을 넣으려면
go build -ldflags "-X main.version=<버전> -X main.release=<vX.Y.Z>" -o agb ./cmd/agb
```

`main.version`이 없으면 `agb version`은 `dev`를 출력하고, `agb skill check`는 CLI와 서버의 판 비교를 건너뜁니다. `main.release`는 `/v1/health` 응답의 `release`가 됩니다.

### Claude Code 플러그인

Claude Code를 쓰는 기기에서는 CLI를 설치한 뒤 한 명령으로 플러그인과 스킬을 함께 설치합니다.

```bash
agb setup claude --actor <ID>     # AGB_ACTOR 가 있으면 --actor 없이 실행
```

설치를 실행하는 행위자가 있어야 합니다. 행위자는 `--actor`, `AGB_ACTOR`, 설정 파일의 `actor` 순서로 정합니다. 훅은 이 명령을 실행한 셸의 환경변수 없이 실행되므로, 서버 주소가 설정 파일에 있어야 합니다(`AGB_URL`, `--url`로만 준 값은 세지 않습니다). 행위자나 설정 파일의 서버 주소가 없으면 아무 단계도 실행하지 않고 종료 코드 2로 끝납니다. 주소는 `agb config set url <주소>`로 저장합니다. 인증 필요 서버(`AGB_AUTH_MODE=required`)라면 `agb config set-token`, `agb auth token --save`, `agb login` 중 하나로 토큰을 한 번만 저장해 여러 에이전트가 공유할 수 있으며, 토큰이 없어도 설치 자체는 진행되지만 인증 필요 서버의 훅 조회는 `401`로 실패합니다. 훅은 기본 설정 파일만 읽으므로 `--config`를 주면 아무 단계도 실행하지 않고 종료 코드 2로 끝납니다.

이 명령은 다음을 차례로 하고, 하나가 실패하면 그 단계 이름과 `claude`의 오류를 보이고 멈춥니다.

1. 마켓플레이스 등록: `claude plugin marketplace add abyss-works/agent-board#main`. 이 저장소가 마켓플레이스를 겸하고, 릴리즈 브랜치 `main`에 고정합니다.
2. 플러그인 설치: `claude plugin install agb@agent-board` (사용자 범위)
3. 스킬 설치: `agb skill install`과 같습니다. `~/.agents/skills/tool-agb`에 쓰고, `~/.claude/skills`가 다른 폴더이면 거기에도 씁니다. `~/.claude/skills/tool-agb`가 링크이면 그대로 둡니다.
4. 훅 행위자 저장: 설정 파일의 `hook_actors`에 `claude`의 값으로 이 실행의 행위자를 쓰고 `훅 행위자 저장: claude → <ID>` 줄로 알립니다. 이 값은 훅만 씁니다. 행위자를 주지 않은 다른 일반 명령은 기본 행위자 `owner`로 실행됩니다.
5. 훅 점검: 훅과 같은 조회를 현재 폴더에서 한 번 하고 결과를 `훅 점검:` 한 줄로 알립니다. 환경변수와 옵션 없이 설정 파일의 값(훅 행위자, 토큰, 주소)만으로 조회합니다. 점검 결과는 종료 코드를 바꾸지 않습니다.
   - `프로젝트 <KEY>의 확인하지 않은 메시지 N건`: 이 폴더에서 시작한 세션에 그 N건이 보입니다. 0건이면 훅은 아무것도 출력하지 않습니다.
   - `이 폴더에서는 프로젝트를 판정할 수 없습니다`: 현재 폴더 위에 `.agb.json`이 없습니다. `.agb.json`이 있는 저장소에서 시작한 세션에만 알림이 나옵니다.
   - `서버에 닿지 않습니다`, `서버가 오류를 돌려주었습니다 (...)`, `서버의 응답을 읽지 못했습니다`, 설정 오류 문구: 그 상태로는 세션에 알림이 나오지 않습니다.

- `claude` 실행 파일이 `PATH`에 없으면 아무것도 설치하지 않고 종료 코드 2로 끝납니다.
- 릴리즈 브랜치(`main`)에 마켓플레이스 파일(`.claude-plugin/marketplace.json`)이 올라가기 전에는 첫 단계인 마켓플레이스 등록이 실패해 멈추므로 스킬도 설치되지 않습니다. 그때는 `agb skill install`을 대신 씁니다.
- 다시 실행해도 됩니다. 이미 등록하고 설치한 것은 그대로 두고, 스킬은 CLI에 내장된 것으로 맞추고, 훅 행위자는 그 실행의 행위자로 바꿉니다.
- 설치한 플러그인은 새 세션부터 동작합니다.

플러그인이 하는 일:

- 플러그인은 훅 설정만 담습니다. 스킬과 실행 파일은 담지 않으며, 훅은 `PATH`의 `agb`를 셸 없이 직접 실행합니다. Windows에서는 `agb.exe`가 `PATH`에 있어야 합니다.
- 세션을 시작할 때(새 세션, 재개, `/clear`, 압축 뒤) `agb hook session-start --tool claude`를 부릅니다. 이 명령은 세션의 작업 폴더가 속한 저장소의 `.agb.json`에서 프로젝트를 찾아, 그 프로젝트 키가 확인하지 않은 메시지를 최대 20건 알립니다. `agb msg list --unread`와 같은 조회이고 확인 표시를 만들지 않습니다.
- 훅의 행위자는 `--actor`, `AGB_ACTOR`, 설정 파일 `hook_actors`의 `claude` 값(도구 이름 영문 대소문자 무시), 설정 파일의 `actor` 순서로 정하며 모두 비어 있으면 기본 행위자 `owner`를 씁니다. Claude Code가 훅을 직접 실행하므로 평소에는 `agb setup claude`가 저장한 훅 행위자로 조회합니다.
- 훅은 Claude Code가 표준 입력으로 준 `session_id`를 요청의 세션 ID로 씁니다. 세션 ID 형식(영숫자로 시작하는 영숫자, `.`, `_`, `-` 1~128자)에 맞지 않으면 `AGB_SESSION_ID`, 설정 파일의 `session_id`, 기본값 순서로 정합니다.
- `.agb.json`이 없거나, 서버 주소가 없거나, 서버가 5초 안에 답하지 않거나 오류(예: 인증 필요 서버에서 토큰 누락으로 인한 `401`)를 돌려주거나, 확인하지 않은 메시지가 없으면 아무것도 출력하지 않습니다. 세션 시작을 막지 않습니다.
- 알림이 나오지 않으면 다음을 확인합니다.
  1. 세션의 작업 폴더에서 `agb setup claude --actor <ID>`를 다시 실행해 `훅 점검:` 줄을 봅니다.
  2. `agb config show`의 `hook_actors`에 `claude=<ID>`가 있고(인증 필요 서버이면) 토큰이 설정되어 있는지 봅니다.
  3. 플러그인이 옛 판이면 훅이 `--tool claude` 없이 불려 훅 행위자를 쓰지 않습니다. 아래 순서로 플러그인을 갱신합니다.
- Bash 도구를 호출하기 전에 `agb hook pre-commit --tool claude`를 부릅니다. 이 명령은 호출이 `git commit`일 때만 그 저장소의 기록 문서를 검사하고, 문제가 있으면 커밋을 사유와 함께 막습니다.
  - 커밋으로 보는 명령: 명령 줄을 `&&`, `||`, `;`, `|`, `&`, 줄바꿈으로 나눈 명령 가운데 `git`으로 시작하고 하위 명령이 `commit`인 것이 있을 때입니다. 앞의 환경변수 지정(`X=y`)과 `git`의 `-C <경로>`, `-c <설정>`은 건너뜁니다. 따옴표 안의 글, here-document의 본문, `#` 주석은 명령으로 보지 않습니다. `git commit --dry-run`, `git commit --help`, 다른 전역 옵션을 준 `git`, `$( )` 안의 명령, 스크립트 안의 커밋, 따옴표나 here-document가 닫히지 않은 명령 줄은 검사하지 않습니다.
  - 검사하는 저장소: 커밋이 실행될 폴더가 속한 git 저장소입니다. 폴더는 세션의 작업 폴더(`cwd`)이고, 명령 줄의 첫 명령이 `cd <경로>`이면 그 경로, `git -C <경로>`를 쓰면 거기서 본 그 경로입니다. 그 저장소 최상위에 `.agb.json`이 있을 때만 검사합니다.
  - 폴더를 정할 수 없으면 검사하지 않습니다. 첫 명령이 아닌 `cd`나 옵션을 준 `cd`, `pushd`, `popd`가 커밋 앞에 있을 때, 커밋이 괄호 `( )`나 중괄호 `{ }` 묶음의 안이나 뒤에 있을 때, `bash -c` 같은 중첩 셸 안에 있을 때입니다. `-C`에 절대 경로를 주면 그 경로로 정합니다. `~`로 시작하거나 `$`가 든 경로와, Windows에서 `/c/...`처럼 `/`로 시작하는 경로는 풀지 않으므로 검사하지 않습니다.
  - 검사하는 파일: `agb doc check`에 파일을 주지 않았을 때와 같습니다. 새 파일이거나 `HEAD`에서 바뀐 파일 중 `.agb.json`의 `documents` 규칙이 맞고 가져온 문서가 아닌 `*.md`입니다. 스테이징하지 않은 파일도 포함하므로, 쓰다 만 기록 문서가 작업 폴더에 있으면 다른 파일의 커밋도 막힙니다.
  - 막혔을 때: 사유의 첫 줄에 검사한 저장소의 경로가, 그 아래에 문제가 있는 파일과 문제가 `agb doc check`의 문구로 적힙니다(4,000자까지, 넘으면 남은 건수). 그 문제를 고친 뒤 다시 커밋합니다. 전체 결과는 그 저장소에서 `agb doc check`로 봅니다.
  - 통과시키는 경우: Bash 도구의 `git commit`이 아니거나, git 저장소가 아니거나, `.agb.json`이 없거나 읽지 못하거나, 검사 자체가 실패하면 아무것도 출력하지 않습니다. 행위자나 토큰이 없거나, 서버가 5초 안에 답하지 않거나 오류를 돌려주면 서버가 필요한 검사(`supersedes`, `related`, `issue`의 대상 확인)만 건너뛰고, 파일만으로 찾은 문제가 있으면 막습니다. `agb`가 `PATH`에 없으면 훅이 실행되지 않고 커밋은 그대로 진행됩니다.
  - 이 훅은 파일을 고치지 않고 서버에 쓰지 않습니다. 사람이 터미널에서 하는 커밋과 Bash 도구가 아닌 도구의 커밋은 검사하지 않습니다.

갱신은 CLI를 먼저, 플러그인을 나중에 합니다. 새 플러그인이 CLI에 없는 명령을 부르지 않게 하는 순서입니다.

- `hook` 명령을 모르는 옛 CLI에서는 세션 시작 훅이 사용법 오류로 끝나 알림이 나오지 않고, 세션에는 훅 오류 알림만 보입니다. 세션 시작은 막지 않습니다.
- 이 판부터의 CLI는 모르는 `agb hook <하위 명령>`을 아무것도 출력하지 않고 종료 코드 0으로 끝냅니다. 플러그인이 CLI보다 새로워 CLI에 없는 훅을 불러도 세션과 도구 호출을 막지 않습니다. 그 훅이 하는 일만 빠집니다.
- v0.14.1 이하의 CLI(v0.14.0과 v0.14.1, `hook` 명령이 없는 그 전 버전)는 그렇지 않습니다. 이 CLI에 커밋 전 훅이 든 플러그인이 붙으면 Bash 도구 호출이 모두 막힙니다. 이 버전을 쓰는 기기는 CLI를 먼저 갱신합니다. 옛 CLI는 모르는 하위 명령에 종료 코드 2로 끝나고, Claude Code는 도구 호출 전 훅의 종료 코드 2를 호출 거절로 처리하기 때문입니다. 이렇게 됐으면 터미널에서 CLI를 갱신하거나, 갱신할 때까지 `claude plugin disable agb@agent-board`로 플러그인을 끕니다.

```bash
go install -trimpath -ldflags "-X main.version=<버전>" github.com/wsk0715/agent-board/cmd/agb@main   # 1. CLI
agb setup claude --actor <ID>                         # 2. 스킬을 새 CLI의 것으로 맞추고 훅 행위자를 저장
claude plugin marketplace update agent-board          # 3. 마켓플레이스 목록 갱신
claude plugin update agb@agent-board                  # 4. 플러그인 갱신 (새 세션부터 적용)
```

제거:

```bash
claude plugin uninstall agb@agent-board
claude plugin marketplace remove agent-board
```

스킬은 `~/.agents/skills/tool-agb` 폴더와, 따로 설치된 경우 `~/.claude/skills/tool-agb` 폴더를 지웁니다.

### 서버 실행

```bash
(cd web && pnpm install && pnpm build)
AGB_WEB_DIR=web/dist ./agb serve
```

`./agb`와 `web/`은 저장소를 clone한 폴더 기준입니다.

- `AGB_TOKEN`과 `AGB_ACTORS`는 선택입니다. `AGB_ACTORS`를 생략하면 기본 행위자(`owner:user,claude:agent,codex:agent,gemini:agent,system:user`)가 등록되며, 그 밖의 유효한 행위자 ID도 첫 요청 시 `agent`로 자동 등록됩니다. `AGB_TOKEN`을 생략해도 내장 웹 인증(개통 링크·패스키·장기 세션 쿠키)으로 바로 쓸 수 있습니다.
- `AGB_AUTH_MODE=required`(기본값)에서 등록된 패스키와 활성 웹 세션이 없는 첫 기동에서는 서버가 표준 오류에 1회용 개통 링크(`/?login=...`, 24시간 유효)를 출력합니다. 브라우저로 열어 진입한 뒤 패스키를 등록하세요. 로컬 전용 실행이면 `AGB_AUTH_MODE=none`이나 `agb serve --local`로 로그인 없이 진입할 수 있습니다.
- `AGB_WEB_DIR`을 지정하지 않으면 웹 화면이 없어서 개통 링크 진입과 에이전트 로그인(`/device`) 승인을 웹 화면으로 할 수 없습니다.
- 기본 주소는 `127.0.0.1:8420`, 기본 데이터 폴더는 `./data`입니다. 로그는 표준 오류에 JSON 한 줄씩 남습니다. 웹 클라이언트는 서버에 등록된 활성 사용자 행위자(`kind=user`)를 씁니다.

### 로컬 서버

`agb serve --local`은 이 기기만 쓰는 로컬 서버를 띄웁니다. `127.0.0.1` 외 주소로는 받지 않고 `AGB_TOKEN`, `AGB_ACTORS`를 묻지 않으며 `AGB_AUTH_MODE=none`으로 동작합니다. 기본 데이터 폴더는 OS 사용자 데이터 폴더(Windows `%LocalAppData%\agb`, macOS `~/Library/Application Support/agb`, Linux `$XDG_DATA_HOME/agb`)이고 `--data-dir`이나 `AGB_LOCAL_DATA_DIR`로 바꿀 수 있습니다.

- CLI의 `local` 접속 대상은 별도 로그인이나 토큰 없이 바로 접속하며, 행위자를 주지 않으면 `owner`로 봅니다. `--actor claude` 등으로 에이전트 행위자를 주면 파라미터만으로 각 행위자 명의를 분리 기록합니다.
- 웹 화면은 루프백(`127.0.0.1`) 접속 시 별도 로그인이나 패스키 없이 바로 진입합니다. `agb web`으로 브라우저를 열 수 있습니다.

### Docker

별도의 `.env`나 `AGB_TOKEN` 생성 없이 바로 실행하면 PostgreSQL과 함께 즉시 기동됩니다. 기본 구성은 루프백(`127.0.0.1`) 전용 `AGB_AUTH_MODE=none`이므로 로그인이나 개통 링크 없이 바로 진입할 수 있습니다.

```bash
docker compose up -d --build
curl http://127.0.0.1:3000/v1/health
```

응답에 `"status":"ok"`가 있으면 서버가 떠 있습니다. 웹 화면은 `http://127.0.0.1:3000/`에서 별도 로그인 없이 바로 열리며, CLI도 토큰 없이 `agb --url http://127.0.0.1:3000 --actor claude health`처럼 즉시 호출할 수 있습니다.

- `Dockerfile`은 웹을 빌드한 뒤 Go 바이너리와 함께 distroless 이미지에 담습니다. 컨테이너 안에서는 `AGB_ADDR=0.0.0.0:3000`, `AGB_DATA_DIR=/data`, `AGB_WEB_DIR=/web`이 기본값입니다.
- `compose.yaml`은 `pg` 서비스(기본 DB·사용자·비밀번호 모두 `agb`, `AGB_PG_*`로 변경 가능)가 준비된 뒤 `agb` 서비스를 띄우고, `AGB_DATABASE_URL`을 자동으로 연결하며 `AGB_AUTH_MODE=${AGB_AUTH_MODE:-none}`과 기본 행위자(`owner:user,claude:agent,codex:agent,gemini:agent`)를 설정합니다.
- 외부에 공개할 때(`AGB_BIND=0.0.0.0` 또는 리버스 프록시 연결 시)는 반드시 `AGB_AUTH_MODE=required`로 전환하고 `AGB_PG_PASSWORD`를 안전한 값으로 바꾸세요. 필요 시 `AGB_TOKEN`(32자 이상)을 함께 지정하거나 첫 기동 로그의 1회용 개통 링크로 진입해 패스키를 등록할 수 있습니다.
- 이미지를 빌드할 때 `AGB_VERSION`을 지정하면 그 값이 `agb version`과 `/v1/health` 응답의 `version`이 됩니다. 기본값은 `dev`입니다.
- 호스트의 `AGB_BIND`(기본 `127.0.0.1`)와 `AGB_PORT`(기본 `3000`)에 포트를 열고, 데이터를 이름 있는 볼륨 `pg-data`와 `agb-data`에 둡니다.

### 서버 환경변수

| 이름 | 필수 | 설명 |
|---|---|---|
| `AGB_AUTH_MODE` | | 인증 모드(선택). `required`(기본, 외부 경계 인증 요구) 또는 `none`(로컬·루프백 전용 무인증 모드). 외부 공개 시 반드시 `required` 사용 |
| `AGB_TOKEN` | | 공용 토큰(선택). 지정하면 32자 이상이며 모든 행위자(`X-Actor`) 요청에 공유 가능. 비워도 내장 웹 인증·직접 토큰 발급(`agb auth token`)·기기 승인으로 동작 |
| `AGB_ACTORS` | | `id:kind` 쉼표 목록(선택). kind는 `user` 또는 `agent`. 생략 시 `owner:user,claude:agent,codex:agent,gemini:agent,system:user`. 미등록 유효 ID는 첫 요청 시 `agent`로 자동 등록 |
| `AGB_DATABASE_URL` | | PostgreSQL 연결 문자열(`postgres://...`). 지정하면 PostgreSQL 모드로 실행, 비우면 SQLite 모드 |
| `AGB_DB_MAX_CONNS` | | PostgreSQL 커넥션 풀 상한(1~1000, 기본 `16`) |
| `AGB_ADDR` | | 수신 주소. 기본 `127.0.0.1:8420` |
| `AGB_DATA_DIR` | | 데이터 폴더. 기본 `./data` |
| `AGB_WEB_DIR` | | 빌드된 웹 클라이언트 폴더. 비우면 웹을 제공하지 않음 |
| `AGB_BACKUP_BUCKET` | | 지정하면 백업을 켬 |
| `AGB_BACKUP_ENDPOINT` | 백업 시 | S3 호환 저장소 주소. `http(s)://호스트[:포트]` 형식 |
| `AGB_BACKUP_ACCESS_KEY_ID`, `AGB_BACKUP_SECRET_ACCESS_KEY` | 백업 시 | S3 호환 저장소 자격 증명 |
| `AGB_BACKUP_PREFIX`, `AGB_BACKUP_INTERVAL`, `AGB_BACKUP_RETENTION` | | 객체 이름 접두어(기본 `agb`), 주기(Go duration 형식, 기본 `1h`), 보존 기간(Go duration 형식, 기본 `672h`) |
| `AGB_EMBEDDING_API_KEY` | | 지정하면 의미 검색을 켬 |
| `AGB_EMBEDDING_URL` | 의미 검색 시 | OpenAI 호환 임베딩 엔드포인트의 전체 URL |
| `AGB_EMBEDDING_MODEL` | 의미 검색 시 | 임베딩 모델 이름 |
| `AGB_EMBEDDING_QUERY_PREFIX` | | 검색어에만 앞에 붙이는 문자열. 값에 적은 `\n` 두 글자는 줄바꿈으로 읽음 |
| `AGB_EMBEDDING_INTERVAL` | | 색인 주기. Go duration 형식, 기본 `1m` |
| `AGB_EMBEDDING_QUERY_TIMEOUT` | | 검색어 임베딩의 두 번째 시도 제한. Go duration 형식, 기본 `10s`. 첫 시도는 5초로 짧게 하고, 실패하면 이 제한 안에 한 번 더 시도하며 두 시도 합계는 15초를 넘지 않음 |
| `AGB_EMBEDDING_PROVIDER` | | 임베딩 요청 본문의 `provider` 필드에 실어 보내는 JSON 객체. 동등한 JSON 객체로 다시 직렬화해 보내며 `{}`를 주면 `"provider":{}`가 실림. 예: `{"order":["<공급자>"]}`. 비우면 필드를 보내지 않음 |

의미 검색의 유사도 하한은 특정 임베딩 모델에 맞춘 값입니다. 다른 모델을 쓰면 검색 결과의 범위가 달라질 수 있습니다. 검색 응답의 `semantic` 필드(`ok`, `disabled`, `failed`)로 의미 검색이 실제로 쓰였는지 알 수 있습니다.

### CLI 설정

CLI는 옵션, 환경변수, 설정 파일 순으로 값을 정합니다. 설정 파일은 사용자 설정 폴더의 `agb/config.json`입니다.

| 환경변수 | 옵션 | 뜻 |
|---|---|---|
| `AGB_URL` | `--url` | 서버 주소 |
| `AGB_ACTOR` | `--actor` | 행위자. 생략 시 기본 `owner` |
| `AGB_USER` | `--user` | 귀속 사용자(선택, `personal` 스코프·`--include-personal` 시 필수) |
| `AGB_SESSION_ID` | `--session-id` | 세션 ID. 기본 `cli-YYYYMMDD` |
| `AGB_CLIENT_HOST` | `--client-host` | 기기 이름. 기본 호스트 이름 |
| `AGB_TOKEN` | (없음) | 공용 토큰. 토큰은 옵션으로 받지 않음 |
| `AGB_CONTEXT` | `--context` | 접속 대상 이름. `local`은 `agb serve --local`의 내장 대상 |

토큰은 설정 파일의 행위자별 토큰, `AGB_TOKEN`, 설정 파일의 공용 토큰 순으로 고릅니다. `local` 대상은 그 앞에 `local-auth.json`의 시드 토큰을 쓰고 `AGB_TOKEN`을 마지막에 씁니다.

이름 붙인 접속 대상을 만들고 고르려면 `agb config set-context <이름> --url <주소>`, `agb config use-context <이름>`, `agb config list-contexts`, `agb config current-context`, `agb config delete-context <이름>`을 씁니다. `--context`와 `AGB_CONTEXT`는 설정 파일의 `current_context`보다 우선합니다. `local`은 등록이 없어도 `127.0.0.1:8420`으로 해석되며, 설정 파일에 토큰이 없으면 `local-auth.json`의 시드 토큰을 자동으로 씁니다.

옛 형식(최상위 `url`, `token`, `tokens`, `actor`)을 읽으면 그 값을 `contexts.default`로 옮기고 원본을 `config.json.bak`으로 남깁니다. `contexts.default`에 같은 필드의 다른 값이 이미 있으면 어느 값을 쓸지 정하지 않고 오류로 멈추며 원본 파일을 바꾸지 않습니다. 알 수 없는 추가 키는 그대로 보존합니다.

## 사용 흐름

에이전트가 기록하고 사용자는 결정한다는 분업을 전제로 합니다. 에이전트의 상세한 사용 절차는 `agb skill install`로 설치되는 스킬 문서에 있습니다.

사용자의 준비:

```bash
agb config set url http://127.0.0.1:8420
agb web                              # 브라우저로 웹 열기 (로컬·무인증 바로 진입 또는 1회용 로그인 링크)
agb auth link --for owner --ttl 15m  # 다른 기기 로그인·사용자 초대용 1회용 링크 발급 (인증 필요 서버)
agb auth token --actor claude        # 원격 서버용 접속 토큰 직접 발급 (여러 에이전트 공유 가능)
agb config set-token                 # (선택) 공용 토큰 또는 발급 토큰을 표준 입력으로 저장
agb --actor owner project create APP "예제 앱"
```

에이전트의 준비:

```bash
# AGB_AUTH_MODE=none 로컬 서버에서는 로그인 없이 바로 사용.
# 원격 서버(AGB_AUTH_MODE=required)는 단일 토큰(agb config set-token / agb auth token / agb login)을 한 번만 설정해 공유:
agb --actor claude login             # (선택) 웹 /device 기기 승인으로 토큰 발급
agb skill install                    # CLI와 같은 판의 사용 절차를 설치 (갱신 상세는 skills/tool-agb/references/setup.md)
agb --actor claude setup claude      # Claude Code 이면 위 줄 대신: 플러그인과 스킬을 함께 설치
export AGB_ACTOR=claude AGB_SESSION_ID=<세션 ID>   # 행위자 명의는 파라미터·환경변수로 분리
```

에이전트의 작업:

```bash
agb agenda -p APP                    # 사용자 차례, 에이전트 할 일, 대기
agb recall "목록 정렬"                # 시작 전에 관련 결정과 사고를 찾음
agb template show bug > body.md      # 본문 템플릿을 파일로 받아 각 제목 아래를 채움
agb issue create -p APP --type bug -t "목록 화면에서 정렬이 풀리는 문제 수정" --body-file body.md
agb issue update APP-12 --status doing
agb session set --location                          # 현재 저장소 작업 위치 기록 및 충돌 확인
agb session start --role subagent --issue APP-12   # 서브에이전트용 자식 세션 ID 발급
agb session set --state waiting_input --reason "정렬 기준 확인 필요"   # 사용자 입력 대기 표시
agb issue comment APP-12 --kind decision --summary "정렬 기준 결정" --body "..."
agb issue comment APP-12 --status done --body "..."
```

사용자는 `agb agenda`의 사용자 차례(검토 대기, 결정 필요, 검증 필요, 대기 세션)를 에이전트에게 말해 답하거나, 웹이나 CLI에서 직접 처리합니다.

```bash
agb --actor owner issue verify APP-12
agb release check -p APP --milestone v1.0
```

기록 문서, 스펙, 간선과 컨텍스트 검색:

```bash
agb context "정렬 기준" -p APP                           # 하이브리드 검색 + 리랭크 + 이웃 확장
agb context "내 메모" -p personal --user owner           # 개인 지식 베이스 전용 검색
agb context "정렬 기준" --include-personal --user owner  # 전체 프로젝트 + 개인 지식 베이스 포함
agb spec put APP auth-spec --title "인증 스펙" --body-file spec.md --wait
agb record add APP 2026-12-01-1000-decision-sort.md --kind decision --body-file doc.md --wait
agb record add personal note.md --kind note --user owner --body-file note.md
agb record archive APP 2026-12-01-1000-decision-sort.md
agb edge add spec:APP/auth-spec supersedes record:APP/2026-12-01-1000-decision-sort.md
agb init -p APP                      # .agb.json 생성. documents 규칙과 new 설정(서식, 출력 폴더)을 채워야 doc new가 동작함
agb doc new decision --slug sort-order --title "정렬 기준"
agb doc check
agb doc sync                         # 커밋된 문서 중 서버에 없는 것을 올림
agb find "정렬 기준"
agb graph APP-12 --depth 2
```

기타:

```bash
agb msg put -p APP --to codex --to-session codex/s1 --to-role runner --issue APP-12 -t "배포 끝" --ttl 3d
agb msg put -p APP --reply-to 12 -t "확인 완료"
agb msg list -p APP --unread          # 내 세션의 브로드캐스트 + 내 세션 지정 미확인 메시지
agb msg list -p APP --issue APP-12    # --to, --to-session, --to-role, --issue, --reply-to 지원
agb msg ack 12 13                     # 처리한 뒤 확인 표시
agb watch -p APP --kind issue.,message. --timeout 5m   # 조건에 맞는 첫 이벤트까지 대기
agb digest --since 3d
agb stats
```

공통 옵션 `--json`, `--table`, `--fields a,b`, `--text`로 출력을 고릅니다. 출력이 파이프나 파일이면 JSON, 터미널이면 표가 기본입니다. 종료 코드는 0 성공, 1 API·네트워크 오류, 2 사용법 오류입니다. 모든 명령의 설명은 `agb --help`와 `agb <명령> --help`에 있습니다.

작업하는 프로젝트 저장소의 코드, 커밋 메시지, 브랜치 이름에는 이슈 키를 넣지 않는 것을 권장합니다. 이슈와 커밋의 연결은 이슈의 `commit:` 참조로 남깁니다.

## API 개요

모든 경로는 `/v1` 아래에 있고 JSON을 주고받습니다. `GET /v1/health`, 웹 인증 공개 경로(`GET /v1/auth/session`, `POST /v1/auth/local`, `POST /v1/auth/links/consume`, `POST /v1/auth/passkey/login/*`, `POST /v1/auth/logout`), 에이전트 로그인 시작 두 요청(`POST /v1/device-authorizations`, `POST /v1/tokens`)만 인증 없이 받습니다.

| 영역 | 경로 |
|---|---|
| 상태 | `GET /health`, `GET /stats`, `GET, POST /actors`, `PATCH /actors/{id}`, `GET /actors/me` |
| 웹·토큰 인증 | `GET /auth/session`, `POST /auth/local`, `POST /auth/tokens`, `POST /auth/links`, `POST /auth/links/consume`, `GET /auth/passkeys`, `POST /auth/passkey/register/*`, `DELETE /auth/passkeys/{id}`, `POST /auth/passkey/login/*`, `POST /auth/logout` |
| 세션 | `GET, POST /sessions`, `GET, PATCH /sessions/{actor}/{session_id}` |
| 프로젝트 | `GET, POST /projects`, `GET, PATCH, DELETE /projects/{key}`, `GET /projects/{key}/activity`, `GET /projects/{key}/overview` |
| 주제 | `GET, POST /projects/{key}/topics`, `PATCH, DELETE /topics/{id}` |
| 마일스톤 | `GET, POST /projects/{key}/milestones`, `GET, PATCH, DELETE /milestones/{id}` |
| 이슈 | `GET, POST /issues`, `GET, PATCH, DELETE /issues/{key}`, `POST, DELETE /issues/{key}/verify`, `POST, DELETE /issues/{key}/claim`, `GET /issues/{key}/claims`, `POST /issues/{key}/comments`, `GET /issues/{key}/activity`, `GET /activity` |
| 에픽·단계·작업 구간 | `GET, POST /projects/{key}/epics`, `GET, PATCH /epics/{key}`, `GET /projects/{key}/ready`, `GET, POST /issues/{key}/spans`, `GET, PATCH /spans/{id}`, `POST /spans/{id}/git`, `GET /epics/{key}/spans`, `GET /sessions/{actor}/{session}/spans`, `GET /commits/{sha}` |
| 스펙·기록·간선·컨텍스트 | `GET /projects/{key}/specs`, `GET, PUT /projects/{key}/specs/{slug}`, `GET, POST /projects/{key}/records`, `GET /projects/{key}/records/{name}`, `POST, DELETE .../records/{name}/archive`, `POST /edges`, `GET /edges/candidates`, `POST /edges/{id}/confirm\|reject`, `DELETE /edges/{id}`, `POST /context/query` |
| 기록 문서(호환) | `GET /projects/{key}/documents`, `POST /projects/{key}/documents:batch`, `GET /documents`(검색), `GET, PUT /projects/{key}/documents/{name}`, `POST, DELETE .../{name}/archive`, `POST, DELETE .../{name}/relations`, `GET .../{name}/activity` |
| 메시지 | `GET, POST /projects/{key}/messages`, `GET, DELETE /messages/{id}`, `POST /messages/{id}/ack` |
| 이벤트 | `GET /events`, `GET /events/stream`(SSE, `Last-Event-ID` 지원) |
| 조회 | `GET /board`, `GET /queue`, `GET /labels`, `GET /agenda`, `GET /digest`, `GET /search`, `GET /graph`, `GET /templates` |
| 로그인과 토큰 | `POST /device-authorizations`, `GET, PATCH /device-authorizations/{user_code}`, `GET, POST /tokens`, `DELETE /tokens/current`, `DELETE /tokens/{id}` |

- 오류는 `{"error": {"code", "message", "details": [{"field", "reason", "message"}]}}` 형태입니다. 지원하지 않는 메서드는 `Allow` 헤더와 함께 405입니다.
- 문서 이름에는 `/`가 들어갈 수 있으므로, 문서 경로는 이름 뒤의 접미어(`/archive`, `/relations`, `/activity`)로 하위 리소스를 구분합니다.
- 서버는 라우트별 요청 수, 5xx 수, 처리 시간 분포를 메모리에 모아 `/v1/stats`로 보여 줍니다. 장시간 연결되는 SSE 스트림(`/v1/events/stream`)은 일반 `routes` 분포와 분리해 `streams`로 집계합니다. 다시 시작하면 0부터 셉니다.

## 웹 클라이언트

`web/`은 React 19, React Router 7, TanStack Query, Tailwind CSS 4, Radix UI로 만든 단일 페이지 앱입니다. 화면은 현황(`/overview`), 보드(`/board`, 드래그로 상태 변경), 이슈 목록과 상세(`/issues`, `/issues/:key`), 활동(`/activity`), 에픽·마일스톤(`/stages`, `/epics/:key`), 세션(`/sessions`), 메시지(`/messages`), 기록 문서(`/documents`), 컨텍스트 검색(`/context`), 스펙(`/specs`), 간선 후보 검토(`/review`), Git 커밋 역조회(`/commits`), 행위자(`/actors`), 기기 승인(`/device`), 토큰 관리(`/tokens`)입니다.

- 로그인은 내장 웹 인증(패스키, 1회용 개통·로그인·초대 링크 `/?login=<코드>`, `HttpOnly` 장기 세션 쿠키 `agb_session` 90일·잔여 60일 미만 자동 연장)으로 동작합니다.
- 서버가 `AGB_AUTH_MODE=none`이거나 `--local` 모드이면 별도 로그인 절차 없이 바로 진입합니다. `AGB_AUTH_MODE=required`인 원격 서버는 첫 기동 시 서버 로그에 출력되는 1회용 개통 링크나 `agb web`·`agb auth link`로 받은 링크로 진입한 뒤 패스키를 등록해 다음부터 패스키로 로그인합니다.
- 브라우저에 토큰을 직접 저장하지 않으며 모든 `/v1` API 요청과 SSE 연결은 같은 출처의 `HttpOnly` 세션 쿠키를 사용합니다. 기기 이름은 `web`으로 고정됩니다.
- 운영 빌드는 같은 출처의 `/v1`을 부릅니다. 개발 서버(`pnpm dev`)는 Vite 프록시로 미리 정한 서버 중 하나를 골라 부릅니다.

## 개발과 테스트

```bash
# Go
gofmt -l $(git ls-files '*.go')
go vet ./...
go build ./...
go test ./...

# 웹 (web/ 에서)
pnpm install --frozen-lockfile
pnpm typecheck
pnpm lint
pnpm test
pnpm build
pnpm dev         # 개발 서버
```

- Go 단위 테스트는 `httptest`와 임시 SQLite 파일로 돕니다. 실제 S3 호환 저장소에 대고 도는 백업 통합 테스트는 빌드 태그 `s3` 뒤에 있습니다.
- 종단 테스트는 빌드 태그 `e2e` 뒤에 있고, 실행 중인 서버가 필요합니다. 운영 서버가 아닌 시험용 서버에 대고 돌립니다.

  ```bash
  AGB_E2E_URL=http://127.0.0.1:8421 AGB_E2E_TOKEN=<공용 토큰> go test -tags e2e -count=1 ./e2e/
  ```

  대상 서버는 `owner:user`와 테스트가 쓰는 에이전트들(`claude`, `codex`, `gemini`, `opencode`, `hermes`)을 선언해야 합니다. 실행마다 임의 접두어의 프로젝트를 새로 만들므로 같은 DB에 반복해서 돌릴 수 있지만, 데이터는 남습니다. 재시작 뒤 데이터 보존을 보는 `TestPersistence`는 `AGB_E2E_PERSIST_KEY`와 `AGB_E2E_PERSIST_PHASE`(`write`/`verify`)를 줄 때만 돕니다.

## 배포

운영 서버는 호스트의 Docker Compose에서 실행합니다. 호스트 설정에 따라 SQLite 또는 PostgreSQL 모드를 사용합니다.

`main`에 푸시하거나 `main`에서 [배포 워크플로](.github/workflows/deploy.yml)를 수동 실행하면 다음 순서로 진행합니다.

1. Go 포맷 검사, `go vet`, `go test`를 실행합니다. 웹은 typecheck, lint, test, build를 실행합니다.
2. `linux/amd64`와 `linux/arm64` 멀티아키텍처 이미지를 GHCR에 발행합니다. SQLite용은 `git-<커밋 7자>`와 `main`, PostgreSQL용은 `git-<커밋 7자>-pg` 태그를 씁니다.
3. 셀프 호스티드 러너가 설정된 배포 스크립트에 커밋 태그를 전달합니다. 호스트 배포가 활성화되어 있으면 스크립트가 Compose 구성을 적용하고 `/v1/health`의 `version`을 확인합니다.

Compose 설정, PostgreSQL 전환, 백업 복원은 [운영 배포 안내](deploy/README.md)를 따릅니다. Kubernetes와 Argo CD 매니페스트는 `k8s/`에 있습니다.

## 관련 문서

- [CHANGELOG.md](CHANGELOG.md): 버전별 변경 사항
- [web/README.md](web/README.md): 웹 클라이언트 개발 서버, 단축키, 검증 명령
