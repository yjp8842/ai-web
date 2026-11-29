# AI-MCMP 포털 화면 (web)

멀티클라우드 GPU 위에 AI 서비스(GPU-VM → Runtime → Model → AI-App)를 배포하고 운영하는 포털 화면이다.
화면은 같은 저장소의 BFF(`../cmd/bff`, `../internal`)가 주는 `/api/v1`만 부르고, CB-Tumblebug · AI-App은 BFF가 부른다.

## 실행

```bash
npm install
npm run dev      # http://localhost:5173, /api는 http://localhost:8080 (BFF)으로 넘김. BFF_URL로 바꿈
npm run build    # 타입 검사 + 번들 (dist/)
npm run lint
```

BFF를 먼저 띄운다(저장소 최상위에서 `make run`, 설명은 `../docs/bff.md`).

## 화면

| 경로 | 화면 | 내용 |
| --- | --- | --- |
| `/` | 첫 화면 | 로딩 메시지 박스 → 포털 시작 |
| `/dashboard` | 대시보드 | KPI, 서비스 카드, 인스턴스 목록(VM 기동 · 중지), 최근 작업, CSP 연결 |
| `/deploy` | AI 서비스 배포 | 구성 템플릿, GPU-VM · Runtime · Model · AI-App 선택(다섯 가지를 다 골라야 배포), VRAM 적합도, 배포 진행 4단계(앱이 없으면 3단계) |
| `/services/:id?` | 서비스 운영 · 기동 | 계층별 기동 · 중지, GPU 스펙, Endpoint · API Key(가림), 배포 로그 |

## 구조

```
src/
  App.tsx              라우팅
  api/                 BFF 클라이언트(client.ts), 타입(types.ts), 폴링(usePoll.ts), 표시 문구(labels.ts)
  components/          AppShell, Badge, Bar, CspChip, Notice, TaskSteps, Source(데이터 출처 표시, mock 전용)
  pages/               IntroPage, DashboardPage, DeployPage, ServicePage
  styles/global.css    디자인 토큰과 공통 클래스
```

## 규칙 요약

- 판정은 BFF가 한다: VRAM 적합도, 모델 ↔ 런타임(AI-App 카탈로그), 응용 ↔ 런타임(`GET /catalog/apps`의 `runtimes`). 화면은 그 결과로 선택지를 막는다.
- 런타임을 바꾸면 그 런타임과 맞지 않는 모델 · 응용 선택이 풀린다.
- 계층 기동은 아래부터, 중지는 위(응용)부터. 규칙 검사는 BFF가 다시 한다.
