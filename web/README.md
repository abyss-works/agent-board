# agent-board-web

agent-board REST API를 브라우저에서 쓰는 웹 클라이언트다. 현황(`/overview`), 보드(`/board`), 이슈(`/issues`), 활동(`/activity`), 에픽·마일스톤(`/stages`), 세션(`/sessions`), 메시지(`/messages`), 기록 문서(`/documents`), 컨텍스트 검색(`/context`), 스펙(`/specs`), 간선 후보 검토(`/review`), Git 커밋 역조회(`/commits`), 행위자(`/actors`), 기기 승인(`/device`), 토큰 관리(`/tokens`) 화면을 제공한다. 행위자는 서버에 선언된 사용자 행위자다.

React 19 + TypeScript, Vite로 빌드하는 SPA다. Tailwind CSS 4, shadcn/ui 구성(radix-ui), TanStack Query, react-router, dnd-kit, react-markdown을 쓴다. 서버 쪽 중계는 없다.

## 실행

Node 22와 pnpm이 필요하다.

```bash
pnpm install
pnpm dev        # http://127.0.0.1:5173
```

개발 서버는 `/api/v1/...` 요청을 대상 서버의 `/v1/...`로 같은 출처 프록시한다. 프록시는 경로만 넘기고 토큰이나 헤더를 넣지 않는다. 대상 서버 주소는 환경변수 `AGB_PROXY_TARGET`으로 정하고, 정하지 않으면 `http://127.0.0.1:8420`이다. Vite의 환경 파일에 적어도 된다.

```bash
AGB_PROXY_TARGET=<서버 주소> pnpm dev
```

운영 빌드(`pnpm build`, 결과는 `dist/`)는 같은 출처의 `/v1`을 부른다. 서버는 환경변수 `AGB_WEB_DIR`로 지정한 폴더의 이 결과를 `/v1` 밖의 경로에서 서빙한다. 배포 구성은 저장소의 `deploy/`에 있다.

## 로그인

인증 모드(`AGB_AUTH_MODE`)와 실행 모드(`--local`)에 따라 진입 방식이 다르다.

1. 무인증 로컬 모드(`AGB_AUTH_MODE=none` 또는 `agb serve --local`): 로그인 화면 없이 바로 진입한다. 사이드바의 패스키 등록 링크·로그아웃 버튼과 `/actors`의 패스키 미등록 경고가 숨겨진다.
2. 인증 필요 서버(`AGB_AUTH_MODE=required`): 내장 웹 인증(패스키/WebAuthn, 1회용 개통·로그인·초대 링크 `/?login=<코드>`, 90일 자동 연장 `HttpOnly` 세션 쿠키 `agb_session`)으로 로그인한다.
   - 첫 기동 시 서버 로그에 출력되는 1회용 개통 링크나 `agb web`·`agb auth link`로 받은 링크로 진입한 뒤 `/actors`에서 패스키를 등록하면 다음부터 패스키로 로그인한다.
   - 브라우저 `localStorage`에 API 토큰을 저장하지 않는다. 모든 `/v1` API 요청과 SSE 연결은 같은 출처의 `HttpOnly` 쿠키를 쓰며, 기기 이름은 `web`으로 고정된다.
   - 구버전에서 `localStorage`에 남아 있던 토큰은 1회 쿠키 세션으로 승격한 뒤 자동 삭제한다.

사이드바 아래쪽에는 현재 행위자 이름이 항상 보인다. 사용자 행위자가 둘 이상이면 전환 메뉴에서 바꿀 수 있다.

## 프로젝트 전환

사이드바 맨 위에는 접속한 서버 주소가 보인다. 선택한 프로젝트는 브라우저가 기억한다. 프로젝트 메뉴에서 전체 프로젝트나 프로젝트 하나를 고르고, 새 프로젝트 만들기, 이름·상태 수정, 삭제(확인 대화상자)를 한다.

## 에픽·마일스톤 (`/stages`)

사이드바의 단계(`/stages`, 기존 `/milestones`에서 리다이렉트, 단축키 `5`)는 고른 프로젝트의 에픽과 마일스톤을 보여 준다. PostgreSQL 모드에서는 3단계(`planned`, `active`, `closed`) 마일스톤을 사용하며, SQLite 모드에서는 `/v1/health`의 `milestone_target_dates` 값에 따라 목표일 입력을 분기한다.

- 행을 누르면 해당 마일스톤으로 거른 이슈 목록(`/issues?milestone=<ID>`)으로 이동한다.
- 이슈 상세, 에픽 상세(`/epics/:key`), 세션 목록(`/sessions`)에서는 세션 귀속 배지(`SessionBadge`)와 작업 구간·Git 커밋 타임라인을 함께 보여 준다.

## 단축키

입력 칸이나 편집 가능한 요소에 포커스가 있거나 Ctrl/Alt/Meta가 눌려 있거나 이슈 패널이 열려 있으면 동작하지 않는다. 다른 단축키는 없다.

| 키 | 이동 |
|---|---|
| `1` | 현황 (`/overview`) |
| `2` | 보드 (`/board`) |
| `3` | 이슈 (`/issues`) |
| `4` | 활동 (`/activity`) |
| `5` | 단계 (`/stages`) |

## 동작 메모

- 모든 조회는 3초마다 다시 불러오고, 새로 생기거나 `updated_at`이 바뀐 이슈와 새 활동을 잠깐 강조한다.
- 이슈를 누르면 보던 화면 위에 오른쪽 패널로 열리고 주소가 `/issues/<키>`로 바뀐다. 아래 화면은 그대로 남아 계속 갱신된다. 패널 안에서 상위·선행 이슈를 누르면 같은 패널의 내용이 바뀐다. 입력 칸 밖의 Esc, 바깥 클릭, 닫기 버튼, 브라우저 뒤로 가기로 닫으면 열기 전 화면으로 돌아간다. 주소로 바로 들어오면 이슈 목록 위에 열리고, 닫으면 이슈 목록으로 간다.
- 보드에서 카드를 끌어 열을 바꾸면 `PATCH`에 `If-Match: "<version>"`을 보낸다. 그 사이에 바뀌었으면(412) 알리고 다시 불러온다. 이슈 상세의 수정도 같다.
- 이슈 본문과 댓글의 마크다운은 원시 HTML을 글자로 보여 주고 `javascript:` 같은 주소를 비우며, 외부 링크에는 `rel="noopener noreferrer"`를 붙인다. CDN 스크립트는 쓰지 않고 폰트(Pretendard)도 npm 패키지로 싣는다.
- 시각은 모두 KST로 표시한다.

## 검증

```bash
pnpm typecheck
pnpm lint
pnpm test
pnpm build
```

테스트는 로직(API 호출 계층, 저장소, 시각·보드·활동 변환, 변경 강조 판정, 단축키 판정, 이슈 패널 배경 위치 판정, 마크다운 sanitize, 마일스톤 진행률과 입력 검사)만 다룬다. 화면 표현은 브라우저에서 확인한다.
