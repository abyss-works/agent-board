# 배포

운영 서버는 Docker Compose에서 실행한다. SQLite 모드는 `deploy/compose.prod.yaml`을 사용하고 PostgreSQL 모드는 `deploy/compose.pg.prod.yaml`을 사용한다. 서버는 `/v1` 아래에 API를 제공하고 다른 경로에서 웹을 서빙한다.

## 이미지와 자동 배포

| 이미지 태그 | 용도 |
|---|---|
| `git-<커밋 7자>` | SQLite용 기본 이미지 |
| `git-<커밋 7자>-pg` | PostgreSQL용 이미지. PostgreSQL 17의 `pg_dump`와 `pg_restore`를 포함한다. |
| `main` | `main`의 최신 SQLite용 이미지 |

`main` 푸시와 `main`에서의 수동 실행은 테스트를 거쳐 `linux/amd64`와 `linux/arm64` 멀티아키텍처 이미지를 GHCR에 올린다. 이후 셀프 호스티드 러너가 호스트의 배포 스크립트를 실행한다.

매니페스트 구성에 쓰이는 아키텍처별 단일 이미지 태그(`git-<커밋 7자>-amd64`, `git-<커밋 7자>-arm64`, `git-<커밋 7자>-pg-amd64`, `git-<커밋 7자>-pg-arm64`)도 함께 발행한다. 일반 배포는 위 표의 멀티아키텍처 공통 태그(`git-<커밋 7자>`, `git-<커밋 7자>-pg`, `main`)를 그대로 사용한다.

워크플로를 적용하기 전에 GitHub Actions의 `production` 환경에 시크릿 `AGB_DEPLOY_SCRIPT`를 설정한다. 값은 러너가 실행할 수 있는 스크립트의 절대 경로다. 이 값이 없거나 파일을 실행할 수 없으면 배포 잡이 중단된다.

- 스크립트 첫 번째 인자는 두 모드에서 공통으로 쓰는 `git-<커밋 7자>`이다.
- 스크립트는 인자를 `AGB_IMAGE_TAG`로 넘겨 호스트에 설정된 Compose 구성을 적용한다. PostgreSQL 구성에서 `-pg`를 붙인다.
- 스크립트는 서비스 헬스의 `version`이 첫 번째 인자와 일치할 때 성공으로 종료한다. 두 이미지의 헬스 버전은 공통 태그를 반환한다.
- 데이터베이스 모드는 호스트가 결정한다. 첫 운영 전환은 아래 절차로 수행하고 검증이 끝난 뒤 자동 배포에 PostgreSQL 구성을 지정한다.

## 호스트 구성

- 비밀값은 접근 권한을 제한한 환경 파일로 전달한다. `AGB_AUTH_MODE`, `AGB_TOKEN`, `AGB_ACTORS`의 의미는 [환경 변수 표](../README.md)를 따른다.
- 운영 및 외부 공개 환경에서는 `AGB_AUTH_MODE=required`(기본값)를 유지해 외부 인증 경계를 켠다. `AGB_AUTH_MODE=none`은 루프백 전용 로컬 실행(`compose.yaml`)에서만 사용한다.
- 인증된 단일 토큰(`AGB_TOKEN` 또는 `POST /v1/auth/tokens`·`agb auth token` 발급 토큰)은 여러 에이전트가 `--actor`/`X-Actor`를 지정해 공유할 수 있으며, 유효한 미등록 행위자 ID는 첫 요청 시 `agent`로 자동 등록된다(명시 비활성화한 행위자는 `403 actor_inactive`로 차단).
- `AGB_BIND`와 `AGB_PORT`는 실제 프록시가 사용할 주소와 포트로 명시한다. 포트 기본값은 3000이다.
- SQLite 데이터는 SQLite Compose 프로젝트의 `agb-data` 볼륨에 보관한다.
- PostgreSQL 데이터는 PostgreSQL Compose 프로젝트의 `agb-pg-data` 볼륨에 보관한다. `agb-pg-scratch`는 백업 임시 파일에 쓴다.
- PostgreSQL 서비스는 호스트에 포트를 게시하지 않는다. 앱은 Compose 네트워크에서 접속한다.
- `AGB_PG_PASSWORD`에는 URL에 안전한 난수 문자열을 쓴다. Compose가 이 값으로 `AGB_DATABASE_URL`을 구성한다.
- 의미 검색과 리랭킹에 `AGB_VOYAGE_API_KEY` 또는 `AGB_OPENROUTER_API_KEY`를 설정한다. 두 키가 없으면 키워드 검색만 동작한다.
- PostgreSQL과 SQLite 백업에 각기 다른 `AGB_BACKUP_PREFIX`를 쓴다. 같은 접두어에서는 두 백업 형식에 한 보존 정책이 적용된다.

### SQLite 수동 배포

환경 파일에 배포할 `AGB_IMAGE_TAG`를 지정한다. 기존 SQLite 데이터가 있는 Compose 프로젝트 이름을 사용한다.

```bash
docker compose -p "$SQLITE_PROJECT" --env-file "$SQLITE_ENV" -f deploy/compose.prod.yaml pull agb
docker compose -p "$SQLITE_PROJECT" --env-file "$SQLITE_ENV" -f deploy/compose.prod.yaml up -d --no-build agb
curl -fsS "$SERVICE_URL/v1/health"
```

SQLite 모드에서 데이터베이스 스키마가 올라간 릴리즈를 되돌리려면 앱을 중지한 다음 이전 버전이 읽을 수 있는 SQLite 사본과 볼륨으로 이전 태그를 실행한다. 사본에서 새로 만든 볼륨의 파일 소유자는 컨테이너 사용자 UID 65532로 맞춘다.

## PostgreSQL 전환

격리 호스트 또는 별도 Compose 프로젝트에서 먼저 실행한다. 운영에 적용할 때는 승인된 이미지 태그, 운영 데이터의 정합 사본과 복구용 사본, 별도 PostgreSQL 백업 접두어, 전환 담당자와 복귀 조건을 준비한다. 이전 SQLite 이미지 태그와 Compose 환경 파일은 SQLite 복귀에 사용한다.

1. 자동 배포와 운영 클라이언트 접근을 일시 정지한다. SQLite 앱을 중지하고, SQLite `.backup`으로 그 시점의 일관된 사본을 만든다. 기존 SQLite 볼륨은 복귀용으로 보관한다.
2. `SQLITE_SNAPSHOT`에 사본의 절대 경로를 지정한다. 사본의 저널 모드를 `DELETE`로 바꾸면 읽기 전용 마운트에서 WAL 보조 파일이 필요 없다. 아래 명령 결과가 `delete`, `ok`인지 확인한다. 컨테이너 UID 65532가 사본을 읽을 수 있어야 한다.

   ```bash
   sqlite3 "$SQLITE_SNAPSHOT" 'PRAGMA journal_mode=DELETE; PRAGMA integrity_check;'
   ```

3. `PG_ENV`에 `AGB_IMAGE_TAG`를 설정하고 SQLite와 구분되는 `PG_PROJECT`를 지정한다. 아래 명령으로 PostgreSQL을 준비한다. 전환 전용의 비어 있는 PostgreSQL DB에만 이관한다. 연결 문자열은 Compose가 앱 컨테이너에 전달한다.

   ```bash
   pg_compose=(docker compose -p "$PG_PROJECT" --env-file "$PG_ENV" -f deploy/compose.pg.prod.yaml)
   "${pg_compose[@]}" build pg
   "${pg_compose[@]}" pull agb
   "${pg_compose[@]}" up -d --wait --no-build pg

   migrate=("${pg_compose[@]}" run --rm --no-deps --entrypoint /agb
     -v "$SQLITE_SNAPSHOT:/migration/agb.db:ro" agb migrate --source /migration/agb.db)
   "${migrate[@]}" --plan
   "${migrate[@]}"
   "${migrate[@]}" --verify-only
   ```

4. 같은 이미지로 이관을 마친 대상에서 검증한다. 이관과 독립 검증 모두 종료 코드가 0이고 검증 표가 모두 `PASS`인지 확인한다. 실패하면 서버 공개를 중단하고 원인을 확인한다.
5. `"${pg_compose[@]}" up -d --no-build agb`로 PostgreSQL 앱을 띄운다. 운영 클라이언트 접근을 막은 상태에서 홈 화면과 `/v1/health`를 확인한다. 헬스의 `version`은 공통 태그와 일치해야 한다.
6. 기존 토큰으로 이슈·문서와 검색을 읽는다. 아래 쿼리가 인제스트 미완료 작업을 반환하는지 확인한다. 0행이면 인제스트가 끝난 상태다.

   ```bash
   "${pg_compose[@]}" exec -T pg psql -X -v ON_ERROR_STOP=1 -U agb -d agb \
     -c "SELECT status, count(*) FROM ingest_job WHERE status <> 'done' GROUP BY status;"
   ```

7. 새 백업이 지정한 접두어에 올라오고 별도 스택에서 복원되는지 확인한다. 검증을 통과하면 운영 클라이언트 접근을 재개한다.

### 복귀 기준

- PostgreSQL에서 운영 쓰기를 재개하기 전이면 PostgreSQL 앱을 중지한다. 기존 SQLite 프로젝트의 환경 파일과 기존 이미지 태그로 보관한 볼륨을 다시 연결한다. SQLite 헬스와 데이터 조회를 확인한 뒤 접근을 재개한다.
- PostgreSQL에서 운영 쓰기를 재개한 뒤에는 접근을 차단하고 PostgreSQL 데이터를 백업한다. SQLite로 돌아가려면 전환 후 쓰기를 보존하고 대조하는 절차가 먼저 필요하다. PostgreSQL 백업 복원 또는 PostgreSQL 상태를 보존하는 버전 복구를 검토한다.
- 두 모드 모두 데이터 볼륨을 그대로 보관한다. 복귀에 볼륨 삭제를 사용하지 않는다.

### PostgreSQL 백업 복원

`AGB_BACKUP_BUCKET`을 지정하면 서버가 `pg_dump -Fc` 아카이브를 오브젝트 저장소의 `<prefix>/agb-<시각>.pgdump`로 올린다. `AGB_BACKUP_INTERVAL`의 기본값은 한 시간이고, 바뀐 데이터가 있을 때 백업한다. `AGB_BACKUP_RETENTION`의 기본값은 672시간이다.

독립된 복원용 스택에서 백업 파일을 빈 데이터베이스에 복원한다. 아카이브가 `vector`와 `pgroonga` 확장을 생성하므로 해당 권한이 있는 역할로 실행한다.

```bash
restore_compose=(docker compose -p "$RESTORE_PROJECT" --env-file "$RESTORE_ENV" -f deploy/compose.pg.prod.yaml)
"${restore_compose[@]}" build pg
"${restore_compose[@]}" up -d --wait --no-build pg
"${restore_compose[@]}" exec -T pg createdb -U agb "$RESTORE_DB"
"${restore_compose[@]}" exec -T pg pg_restore --exit-on-error --no-owner \
  -U agb -d "$RESTORE_DB" < "$PG_BACKUP_FILE"
```

복원한 데이터베이스의 프로젝트·이슈·레코드 수와 대표 데이터 조회를 백업 시점에 기록한 값과 대조한다.

### 기존 API 동작 차이

PostgreSQL 모드 서버는 SQLite 모드의 조회·목록·쓰기 경로를 같은 요청·응답 형태로 제공한다. 설계상 달라지는 점은 다음과 같다.

- 프로젝트 키는 대소문자를 구분하지 않으며 프로젝트 목록에 `GLOBAL`과 개인 지식 베이스(`personal`)는 나오지 않는다.
- 개인 지식 베이스(`personal` 예약 별칭)는 명시적 `X-User` 헤더를 요구하며, 첫 쓰기 시 사용자별 내부 프로젝트로 지연 생성된다. 기본 검색·프로젝트 목록에서는 격리되고(`include_personal=true`와 명시적 `X-User`가 있을 때만 포함), 이슈·에픽·마일스톤·메시지 등 동적 트래커 쓰기는 `422 project_scope_required`로 거절된다.
- 주제(topic)는 라벨로 합쳐졌다. `/topics`는 읽기만 되고 쓰기는 `410 topic_removed`다.
- 마일스톤 상태는 `planned`/`active`/`closed`다(`open`은 `planned`/`active`로 대응). `target_date`는 지원하지 않고 값을 주면 `422 target_date_removed`다.
- 이슈의 `parent`는 `source_issue_key`를 가진 에픽으로, `depends_on`은 확정된 `depends_on` 간선으로 저장된다.
- `acknowledged`는 지원하지 않는다.
- 유사(`similar`) 간선과 의미 검색 결과는 임베딩이 켜져 있을 때만 나온다.

### 임베딩·리랭커 경로와 폴백

임베딩(`voyage-4`)과 리랭킹(`rerank-3-lite`)은 Voyage 직결을 1차로, OpenRouter(`mongodb/voyage-4`, `mongodb/rerank-3-lite`)를 폴백으로 쓴다. 두 경로는 같은 모델과 차원(1024)이어야 하며 다르면 서버가 기동하지 않는다.

- 폴백 조건: Voyage 키 미설정, HTTP 401·402·403, 429, 5xx, 전송 오류, 1차 호출의 지연 상한 초과.
- 401·402·403이면 `AGB_EMBED_AUTH_COOLDOWN` 동안, 429·5xx·지연이면 `AGB_EMBED_SOFT_COOLDOWN` 동안 Voyage를 건너뛴다. 상태는 프로세스 메모리에만 있어 재시작하면 초기화된다.
- 두 경로가 모두 실패하면 조회는 PGroonga 단독과 RRF로, 색인은 재시도와 `dead_letter`로 처리한다.
- 컨텍스트 조회 응답의 `embed_provider`, `rerank_provider`가 실제로 쓴 경로(`voyage` 또는 `openrouter`)를 보여 준다. 캐시에서 답한 질의 임베딩은 비어 있다.
- 폴백이 일어나면 서버 로그에 `model provider fallback`이 `operation`, `from`, `to`, `reason`과 함께 남는다. 키와 주소는 남기지 않는다.
