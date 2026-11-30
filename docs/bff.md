# AI-MCMP 포털 BFF

포털(React)이 부르는 포털 전용 백엔드다. 화면은 이 BFF의 `/api/v1`만 부르고, BFF는 AI-API(개방형 API Facade, `../ai-api`)를 부른다. CB-Tumblebug · AI-App은 AI-API가 부르며, 기관 계정도 AI-API에만 있다.

```
화면 ─▶ BFF /api/v1 (서비스 합성 · 작업 · 배포 순서 · 화면 규칙) ─▶ AI-API /v1/infra · /v1/app ─▶ Tumblebug · AI-App
```
설계는 "AI-MCMP 포털 백엔드 연동 설계안 (초안)" 문서를 따른다.

## 모드

| 모드 | 데이터 | 상태를 바꾸는 요청 (배포 · 기동 · 중지) |
| --- | --- | --- |
| `api` (기본) | AI-API(`AIAPI_URL`)가 주는 값. AI-API가 mock이면 저장해 둔 응답, live면 실데이터 | 배포 실행기(`internal/liveexec`)가 AI-API를 부름. 실제로 바뀌는지는 AI-API의 `AIAPI_MODE`(mock은 흉내, live는 조회만, live-write일 때만 실제로 바뀜). 꺼져 있으면 501 |
| `mock` | AI-API 없이 BFF 혼자, 2026-11-26 통합 VM 응답(`internal/fixtures/data`) | 메모리에서 시뮬레이션 (`internal/mockexec`) |

## 실행

```bash
cd ../ai-api && make run                   # AI-API, mock, :8081 (먼저)
make run                                   # BFF, api 모드, :8080
```

설정은 저장소 최상위의 `.env`에 둔다(docker compose도 같은 파일을 읽는다). `.env.example`을 복사해 채우고 git에 올리지 않는다. 기관 계정은 여기에 두지 않는다(AI-API의 `.env`). BFF는 기동할 때 작업 디렉터리의 `.env`를 읽고(`BFF_ENV_FILE`로 다른 파일 지정), 셸이나 배포 환경에 이미 있는 값이 파일보다 우선한다. 로그에는 읽은 키 이름만 남긴다.

실데이터로 보려면 AI-API를 live로 띄운다(SSH 터널 1323 · 8090, `../ai-api/README.md`). BFF는 그대로 둔다.

| 환경변수 | 기본값 | 뜻 |
| --- | --- | --- |
| `BFF_ENV_FILE` | `.env` | 읽을 설정 파일 |
| `BFF_ADDR` | `:8080` | 듣는 주소 |
| `BFF_MODE` | `api` | `api` 또는 `mock` (`live`는 `api`로 읽음) |
| `AIAPI_URL` | `http://localhost:8081` | AI-API 주소 |
| `NS_ID` | `gpu-vm` | Tumblebug 네임스페이스 |
| `BFF_INFRA_ID` | `gpu-vm` | 새 노드를 더할 infra (설계안 결정 10) |
| `BFF_ROOT_DISK_GIB` | `128` | 새 노드의 루트 디스크 |
| `BFF_IMAGES_FILE` | 없음 | `{specId: imageId}` JSON. 내장 기본 이미지(통합 VM 노드 3개)에 더하거나 바꿈, 빈 값이면 뺌 |
| `BFF_FALLBACKS_FILE` | 없음 | `{specId: [specId, …]}` JSON. 재고가 없을 때 차례로 시도할 대체 스펙(`liveexec.DefaultFallbacks`)에 더하거나 바꿈, 빈 목록이면 뺌. 목록에 고른 스펙을 넣으면 그 자리에서 시도(없으면 맨 앞) |
| `BFF_WEB_DIR` | 없음 | 빌드한 화면(`web/dist`) 폴더. 주면 `/api` 밖의 경로에 화면을 내보낸다(컨테이너는 `/app/web`). 개발 때는 비워 두고 Vite를 쓴다 |
| `BFF_FIXTURES_DIR` | 없음 (내장 데이터) | mock 데이터를 파일에서 읽을 때 |
| `BFF_MOCK_SPEED` | `1` | mock 단계 대기 배율 (0.1이면 10배 빠름) |
| `BFF_VLLM_MARGIN_GIB`, `BFF_OLLAMA_MARGIN_GIB` | `4`, `1.5` | VRAM 적합도 여유분 |
| `BFF_UPSTREAM_TIMEOUT_SECONDS` | `30` | AI-API 호출 타임아웃 (노드 그룹 생성은 35분) |

화면은 `make web`(`web/`에서 `npm run dev`)으로 띄우면 Vite가 `/api`를 `http://localhost:8080`으로 넘긴다 (`BFF_URL`로 변경).

## API

응답은 모두 `{data, meta{traceId, mode, total?}, error{code, message, details?}}` 봉투다. 요청마다 `X-Trace-Id`가 붙고 AI-API에 그대로 넘겨 기관 호출까지 같은 trace로 이어진다.

| 메서드 · 경로 | 하는 일 |
| --- | --- |
| GET `/api/v1/status` | BFF 모드, AI-API 모드 · 쓰기 허용(`aiApi`), 네임스페이스, AI-App(dry-run · Semaphore) · Tumblebug 연결 상태 |
| GET `/api/v1/connections?provider=` | verified CSP 연결 |
| GET `/api/v1/catalog/specs` | GPU 스펙 (1차: 네임스페이스의 기존 노드 스펙과 이미지가 설정된 스펙. 기존 노드를 지워도 목록이 비지 않음). `fallbacks`는 재고가 없을 때 차례로 시도할 스펙 |
| GET `/api/v1/catalog/runtimes`, `/catalog/apps` | AI-App 카탈로그. 응용에는 쓸 수 있는 런타임(`runtimes`, 없으면 모두)이 붙음 |
| GET `/api/v1/catalog/models?q=&specId=&verified=&deployable=&limit=&offset=` | 모델 + `specId`를 주면 아티팩트별 VRAM 적합도 |
| GET `/api/v1/services`, `/services/{id}` | 서비스 = 노드 1개 (`{infraId}~{nodeId}`), 3계층 상태 |
| GET `/api/v1/services/{id}/endpoints` | 추론 · 응용 주소, 모델 이름(API의 `model` 값 = 아티팩트 `ref`), API Key는 끝 4자만 |
| POST `/api/v1/services/{id}/api-key` | 추론 API Key 원문 (응용에 모델을 등록할 때). `no-store`, 로그에는 본 사실만 남고 키는 남지 않음. Ollama는 404 |
| GET `/api/v1/services/{id}/logs?tail=` | AI-App 배포 로그 (키 · 토큰 · 비밀번호 가림) |
| POST `/api/v1/services` (`Idempotency-Key`) | 서비스 생성 작업. 202 + 작업 (GPU-VM → Runtime → Model → AI-App, 응용이 없으면 3단계) |
| POST `/api/v1/services/{id}/layers/{vm\|inference\|app}/{start\|stop}` | 계층 기동 · 중지. 202 + 작업 |
| POST `/api/v1/services/{id}/start-all`, `/stop-all` | 전체 기동 · 중지 |
| DELETE `/api/v1/services/{id}` | 서비스 삭제 작업 (응용 → 추론 내리기 → VM 종료 → 노드 기록 삭제). 생성에 실패한(Failed) VM은 종료할 VM이 없어 기록만 지운다. 마지막으로 그 노드 그룹의 보안 그룹도 지운다(실패해도 작업은 성공으로 끝나고, 남은 것은 `sharedResources` 해제로 정리). **포털이 만든 VM(`managed-by: ai-mcmp-portal`)만**, 아니면 403 `FORBIDDEN` |
| GET `/api/v1/instances` | 네임스페이스의 모든 노드 |
| GET `/api/v1/tasks?serviceId=`, `/tasks/{id}` | 작업 진행 (단계, AI-App phase) |

오류 코드: 400 `VALIDATION`(응용과 런타임이 맞지 않음 포함), 403 `FORBIDDEN`(포털이 만들지 않은 VM 삭제), 404 `NOT_FOUND`, 409 `CONFLICT`(전환 중 · 이름 중복 · 하위 계층 미기동 · AI-App dry-run), 422 `UNPROCESSABLE`(VRAM 부족), 501 `NOT_ENABLED`(AI-API가 쓰기를 막음), 502 `UPSTREAM_ERROR`, 504 `UPSTREAM_TIMEOUT`.

## 배포 실행기

`api` 모드의 버튼은 모두 `internal/liveexec`가 AI-API를 불러 처리한다. 버튼마다 하는 일:

| 버튼 | AI-API 호출 |
| --- | --- |
| 배포 시작 | `POST /v1/infra/infras/{infra}/node-groups/review` → `/node-groups`(기존 infra에 노드 그룹 = 서비스 이름, 노드 `이름-1`) → 노드가 Running · 공인 IP가 될 때까지 10초 간격 → `POST /v1/app/deployments`(추론) → progress 5초 간격(Runtime · Model 단계로 나눔) → 추론 주소로 응용 env를 만들어 응용 배포 |
| VM 기동 · 중지 | `POST /v1/infra/infras/{infra}/nodes/{node}/resume` · `suspend` 후 Running · Suspended 대기 |
| 추론 · 응용 중지 | `DELETE /v1/app/deployments/{id}` 후 `removed` 대기 |
| 서비스 삭제 | 응용 · 추론 `DELETE /v1/app/deployments/{id}` → `POST …/nodes/{node}/terminate` → Terminated(또는 없음)까지 대기 → `DELETE /v1/infra/infras/{infra}/nodes/{node}`. 단계가 실패하면 거기서 멈춤. AI-App이 연 보안 그룹 포트는 같은 CSP의 다른 노드와 함께 쓰므로 닫지 않음 |
| 추론 · 응용 기동 | `POST /v1/app/deployments/{id}/redeploy`. 응용은 env의 추론 주소만 지금 값으로 보내고 나머지(Langflow 비밀번호 등)는 AI-API가 이전 요청에서 이어 씀(재개한 VM은 IP가 바뀔 수 있음) |

응용 env: dify `VLLM_BASE_URL`, open-webui `OLLAMA_BASE_URL`(`/v1` 없이), langflow `MODEL_BASE_URL` · `MODEL_API_KEY`(vLLM) · `LANGFLOW_SUPERUSER_PASSWORD`. Langflow의 `MODEL_API_KEY`는 `POST /v1/app/endpoints/api-key`로 받는다. 실패하면 단계에 기관의 `message`를 남기고, 만든 VM은 지우지 않는다. 대기 상한은 VM 30분, AI-App 배포 · 내리기 70분. 작업은 메모리에만 있어 BFF를 다시 켜면 진행 중이던 작업 추적이 끊긴다(배포 자체는 AI-App에서 계속됨).

## 규칙

- VM 상태는 Tumblebug 노드 `status`와 `targetAction`, 추론 · 응용 상태는 그 노드의 최신 AI-App 배포(dry-run 제외)로 정한다.
- GPU-VM 생성은 재고가 없으면 다음 후보로 넘어간다 (`liveexec/vm.go`). 판단은 Tumblebug가 실패한 노드에 남기는 `failure.class`로 한다.
  1. 첫 후보(보통 고른 스펙, GCP는 us-west4)를 zone 지정 없이 만든다. Tumblebug이 그 스펙을 제공하는 zone을 고른다.
  2. `ZoneCapacity`(그 zone만 재고 없음)면 같은 리전의 다른 zone으로 다시 만든다. CSP가 알려 준 zone(AWS)을 먼저, 그다음 스펙이 제공되는 zone 순이다.
  3. `RegionCapacity`(리전 전체)이거나 zone을 다 써도 안 되면 대체 스펙으로 넘어가 같은 순서로 시도한다. Tumblebug 사전 확인에서 `SoldOut`인 스펙은 시도하지 않는다. 기본 순서는 ETRI CLI와 같다. AWS는 `g6.2xlarge` → `g6.4xlarge` → `g6.xlarge` → `g5.2xlarge`(모두 us-east-1)이다. GCP는 `g2-standard-8`로 us-west4 → us-central1 → us-east1 → us-west1 → northamerica-northeast2이며, 고른 us-central1보다 us-west4를 먼저 시도한다(대체 목록에 고른 스펙을 넣으면 그 자리에서 시도한다). 모두 GPU 메모리가 24GB라 모델 적합도 판정이 그대로 맞는다.
  4. 고른 스펙에서 쿼터 · 권한 · 요청 오류(`AccountQuota` 등)가 나면 바로 멈춘다. 다른 스펙으로 넘어가면 원인이 가려지기 때문이다. 대체 스펙이 쓸 수 없으면(이미지 없음, 쿼터 초과, 검토 거절) 건너뛴다.
  - 시도마다 노드 그룹 이름을 바꾼다(`이름`, `이름-r2`, `이름-r3` …). Tumblebug이 같은 이름의 보안 그룹을 다른 zone 네트워크에서 다시 쓰면 SSH가 막히기 때문이다(AI-App `docs/api/etri.md`). 한 생성 안에서는 같은 이름을 다시 쓰지 않고(지운 노드의 보안 그룹은 남음), 다른 서비스가 쓰는 이름은 건너뛴다. 입력한 이름은 노드 라벨 `aimcmp-service-name`에 남기고 화면은 그 이름을 쓴다. 실패한 시도의 노드 기록은 이번 생성이 만든 것(라벨로 확인)만 지우고(AI-API `DELETE …?force=true`, Failed 노드만 허용), 그 노드 그룹의 보안 그룹(`{infra}-{group}`)도 지운다(AI-API `DELETE …/node-groups/{group}/security-group`, 노드가 남은 그룹은 409). 보안 그룹이 남으면 같은 이름의 다음 생성이 다른 리전에서 그것을 다시 써 실패한다(11/30 us-west4). zone마다 만든 네트워크 · SSH 키는 Tumblebug에 남으니 Tumblebug의 `DELETE /ns/{ns}/sharedResources?dryRun=true`로 보고 지운다(쓰는 VM이 없는 자동 생성 자원만 지움). 한 번의 생성에서 최대 24번 시도한다(ETRI CLI 목록 전체).
  - AWS 대체 스펙은 같은 리전이라 고른 스펙의 AMI를 쓰고, GCP 이미지는 리전과 상관없이 같은 이미지를 쓴다. AWS에서 다른 리전으로 가는 대체 스펙은 `BFF_IMAGES_FILE`에 이미지를 넣어야 한다.
- 생성 작업의 단계는 시안을 따른다: GPU-VM 생성(사전 검토 포함) → Runtime 설치 · 기동 → Model 배포 · 로드 → AI-App 배포 · Endpoint 발급(응용을 고른 경우만). Runtime과 Model은 AI-App 추론 배포 한 번이고, `portal.InferenceStep`이 phase로 나눈다(서비스 응답 대기부터 Model).
- AI-App이 dry-run이면 배포와 추론 · 응용 기동 · 중지를 409로 거절한다. dry-run에서는 AI-App이 노드에 아무것도 하지 않는데 VM 생성은 실제로 되기 때문이다. VM만 바꾸는 요청은 Tumblebug로 가므로 막지 않는다.
- 응용과 런타임: Open WebUI는 Ollama 전용(AI-App 시작 스크립트가 `OLLAMA_BASE_URL`을 요구), Dify · Langflow는 둘 다. 규칙은 `portal.appRuntimes` 한 곳에 있다. 모델과 런타임은 AI-App 카탈로그의 `artifacts[].runtimes`를 따른다.
- 기동은 GPU-VM → 추론 서비스 → AI-App 순서이고 하위 계층이 실행 중이어야 한다. 추론 서비스를 내리면 AI-App부터 내린다. VM 중지는 suspend이고 배포 기록은 남긴다.
- GPU 모델 · VRAM은 노드 상세가 아니라 스펙(`GET /v1/infra/specs/{specId}`, Tumblebug `/ns/system/resources/spec`)에서 읽고 10분 캐시한다.
- VRAM 적합도 r = (아티팩트 sizeGiB + 여유분) ÷ (GPU 메모리 × 개수). 0.8 이하 적합, 0.95 이하 빠듯함, 넘으면 배포 거절. 크기를 모르면 "모름". vLLM에서 `--max-model-len` 없이 컨텍스트가 32768보다 길면 한 단계 낮춘다.
- AI-App 배포 기록의 compose 원문과 env 값은 디코딩하지 않으므로 응답에 나가지 않는다.

## 아직 없는 것

로그인 · RBAC(설계안: 세션 → Keycloak, 이번 범위 밖), 실제 통합 VM에서 VM 생성 · 배포 시험, recommendSpec · searchImage 연결, GPU 사용률(Prometheus), 작업 영속화(지금은 메모리).

## 테스트

```bash
go test -race ./...
```
