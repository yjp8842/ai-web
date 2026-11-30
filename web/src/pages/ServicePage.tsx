import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import AppShell from '../components/AppShell'
import Badge from '../components/Badge'
import CspChip from '../components/CspChip'
import Notice from '../components/Notice'
import { isFakeService, src } from '../components/Source'
import TaskSteps from '../components/TaskSteps'
import AppConnect from '../components/AppConnect'
import ServiceFoot from '../components/ServiceFoot'
import { api, errorText } from '../api/client'
import { PHASE_LABEL, STATUS_LABEL, overallBadge, statusBadge, taskLabel } from '../api/labels'
import type { Layer, LayerKey, Service } from '../api/types'
import { usePoll } from '../api/usePoll'

const PlusIcon = () => (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true">
    <path d="M12 5v14M5 12h14" />
  </svg>
)

const PORTAL = 'ai-mcmp-portal'

const FW: Record<LayerKey, string> = { vm: 'AI-Infra FW', inference: 'AI-App FW', app: 'AI-App FW' }

/** Start needs the layer below running; nothing changes while the service is busy. */
function canStart(svc: Service, i: number): string | undefined {
  const l = svc.layers[i]
  if (svc.busy) return '전환 중'
  if (l.status === 'running') return '실행 중'
  if (i > 0 && svc.layers[i - 1].status !== 'running') return `${svc.layers[i - 1].label} 기동 후 가능`
  if (i > 0 && !l.deploymentId) return '배포 기록 없음'
  return undefined
}

function canStop(svc: Service, l: Layer): boolean {
  return !svc.busy && l.status === 'running'
}

export default function ServicePage() {
  const navigate = useNavigate()
  const { id } = useParams()
  const [actionError, setActionError] = useState<string>()
  const [taskId, setTaskId] = useState<string>()
  // The whole API key is fetched only to copy it; it is shown only when the
  // clipboard refuses, so it can be copied by hand.
  const [shownKey, setShownKey] = useState<{ id: string; key: string }>()
  const [keyError, setKeyError] = useState<string>()
  const [copied, setCopied] = useState(false)
  // Deletion asks for the service name first; it cannot be undone.
  const [confirmDel, setConfirmDel] = useState<string>()
  const [delText, setDelText] = useState('')

  const list = usePoll(async () => (await api.services()).data, 4000)
  const services = list.data ?? []
  const svc = services.find((s) => s.id === id) ?? services[0]

  const task = usePoll(async () => (taskId ? (await api.task(taskId)).data : undefined), taskId ? 1500 : 0, [taskId])
  const logs = usePoll(async () => (svc ? (await api.logs(svc.id, 30)).data : []), 15000, [svc?.id])
  const svcTasks = usePoll(async () => (svc ? (await api.tasks(svc.id)).data : []), 4000, [svc?.id])
  const fakeSvc = !!svc && isFakeService(svc)
  const touched = (svcTasks.data ?? []).length > 0
  const mark = fakeSvc ? src('fake', '목에서 만든 서비스') : touched ? src('fake', '버튼으로 바뀐 상태') : src('real')
  const markStatic = fakeSvc ? src('fake', '목에서 만든 서비스') : src('real')

  const run = async (fn: () => Promise<{ data: { id: string } }>) => {
    setActionError(undefined)
    try {
      const r = await fn()
      setTaskId(r.data.id)
      list.refresh()
    } catch (e) {
      setActionError(errorText(e))
    }
  }

  const header = (
    <Link className="btn" to="/deploy">
      <PlusIcon />새 AI 서비스 배포
    </Link>
  )

  if (!svc) {
    return (
      <AppShell crumb={['AI-MCMP', 'AI 서비스', '운영 · 기동']} title="서비스 운영 · 기동" actions={header}>
        {list.error && <Notice kind="error">서비스를 불러오지 못했습니다: {list.error}</Notice>}
        <div className="card empty">{list.loading ? '불러오는 중…' : '등록된 서비스가 없습니다. 새 AI 서비스를 배포해 주세요.'}</div>
      </AppShell>
    )
  }

  const modelEp = (svc.endpoints ?? []).find((e) => e.kind === 'model-api')
  const key = shownKey?.id === svc.id ? shownKey.key : undefined
  const copyKey = async () => {
    setKeyError(undefined)
    let k: string
    try {
      k = (await api.apiKey(svc.id)).data.apiKey
    } catch (e) {
      setKeyError(errorText(e))
      return
    }
    try {
      await navigator.clipboard.writeText(k)
      setShownKey(undefined)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch {
      setShownKey({ id: svc.id, key: k })
      setKeyError('클립보드에 복사하지 못해 키를 표시했습니다. 직접 선택해 복사하세요.')
    }
  }
  const appEp = (svc.endpoints ?? []).find((e) => e.kind === 'app')
  const allRunning = svc.layers.every((l) => l.status === 'running')
  const gpu = svc.spec?.gpu

  return (
    <AppShell
      crumb={['AI-MCMP', 'AI 서비스', '운영 · 기동']}
      title="서비스 운영 · 기동"
      subtitle="GPU-VM 위의 추론 서비스(Runtime + Model)와 AI-App을 계층 순서대로 기동하고 Endpoint를 확인합니다."
      actions={header}
    >
      {list.error && <Notice kind="error">최신 상태를 불러오지 못했습니다: {list.error}</Notice>}
      {actionError && <Notice kind="error">{actionError}</Notice>}

      <div role="group" aria-label="서비스 선택" className="tabs">
        {services.map((s) => {
          const on = s.id === svc.id
          return (
            <button key={s.id} type="button" {...(isFakeService(s) ? src('fake') : src('real'))} className={`tab${on ? ' tab-on' : ''}`} aria-pressed={on} onClick={() => navigate(`/services/${encodeURIComponent(s.id)}`)}>
              <span className="tab-top">
                <CspChip csp={s.csp} />
                <Badge kind={overallBadge(s.overall.badge)}>{s.overall.label}</Badge>
              </span>
              <span className="mono" style={{ fontSize: 13, fontWeight: 600 }}>
                {s.name}
              </span>
              <span className="cap">{s.description}</span>
            </button>
          )
        })}
      </div>

      <section className="card svc-head-card" aria-labelledby="h-svc" {...mark}>
        <div className="svc-head-id">
          <div className="svc-head-title">
            <h2 id="h-svc" className="h2 mono" style={{ fontWeight: 500 }}>
              {svc.name}
            </h2>
            <Badge kind={overallBadge(svc.overall.badge)}>{svc.overall.label}</Badge>
          </div>
          <div className="svc-meta">
            <span>
              {svc.csp.toUpperCase()} · <span className="mono">{svc.region}</span>
            </span>
            <span>{gpu ? `${gpu.model} × ${gpu.count} · ${gpu.memoryGB}GB` : 'GPU 정보 없음'}</span>
            <span>
              공인 IP <span className="mono">{svc.layers[0].status === 'running' ? svc.publicIp : '—'}</span>
            </span>
            <span className="cap">
              infra <span className="mono">{svc.infraId}</span> · 노드 <span className="mono">{svc.nodeId}</span>
            </span>
          </div>
        </div>
        <div className="actions">
          <button type="button" className="btn" onClick={() => void run(() => api.all(svc.id, 'stop'))} disabled={svc.busy || !svc.layers.some((l) => l.status === 'running')}>
            전체 중지
          </button>
          <button type="button" className="btn btn-go" onClick={() => void run(() => api.all(svc.id, 'start'))} disabled={svc.busy || allRunning}>
            전체 기동
          </button>
          <button
            type="button"
            className="btn btn-danger"
            onClick={() => {
              setConfirmDel(svc.id)
              setDelText('')
            }}
            disabled={svc.busy || svc.managedBy !== PORTAL}
            title={svc.managedBy === PORTAL ? 'GPU-VM까지 지웁니다' : `포털이 만든 VM만 삭제할 수 있습니다 (관리: ${svc.managedBy || '표시 없음'}). 담당 기관에 요청하세요`}
          >
            서비스 삭제
          </button>
        </div>
      </section>

      {confirmDel === svc.id && (
        <section className="card sec confirm-del" aria-label="서비스 삭제 확인">
          <span className="h2" style={{ fontSize: 14 }}>
            서비스 삭제
          </span>
          <span>
            AI-App과 추론 서비스를 내리고 GPU-VM을 종료한 뒤 기록까지 지웁니다. <b>되돌릴 수 없습니다.</b> VM이 지워지면 CSP 비용도 멈춥니다. 확인을 위해 서비스 이름{' '}
            <code className="mono">{svc.name}</code>을 입력하세요.
          </span>
          <input className="inp mono" value={delText} onChange={(e) => setDelText(e.target.value)} aria-label="삭제할 서비스 이름" autoFocus />
          <div className="actions">
            <button type="button" className="btn" onClick={() => setConfirmDel(undefined)}>
              취소
            </button>
            <button
              type="button"
              className="btn btn-danger-solid"
              disabled={delText !== svc.name}
              onClick={() => {
                setConfirmDel(undefined)
                void run(() => api.deleteService(svc.id))
              }}
            >
              삭제
            </button>
          </div>
        </section>
      )}

      {task.data && (
        <section className="card sec" aria-label="진행 중인 작업" style={{ gap: 4 }} {...src('fake', '시뮬레이션')}>
          <div className="prog-head">
            <h2 className="h2" style={{ fontSize: 14 }}>
              작업 · {taskLabel(task.data.kind)}
            </h2>
            <span className="cap">{task.data.status === 'running' ? '진행 중' : task.data.status === 'succeeded' ? '완료' : '실패'}</span>
          </div>
          <TaskSteps task={task.data} />
        </section>
      )}

      <div className="svc-grid">
        <section className="card svc-main" aria-labelledby="h-layer" {...mark}>
          <div className="svc-main-head">
            <div className="sec-head">
              <h2 id="h-layer" className="h2">
                계층별 기동 제어
              </h2>
              <span className="cap">기동 순서 GPU-VM → 추론 서비스 → AI-App · 중지는 위에서부터</span>
            </div>
            <div className="stack-fig" aria-label="스택 구성도">
              <div className="stack-top" style={{ gridTemplateColumns: 'repeat(2, minmax(0, 1fr))' }}>
                {[svc.layers[2], svc.layers[1]].map((b) => (
                  <div key={b.key} className={`sv sv-${b.status}`}>
                    <span className="sv-l">{b.label}</span>
                    <span className="sv-c">{b.component || '—'}</span>
                    <span className="cap">{STATUS_LABEL[b.status]}</span>
                  </div>
                ))}
              </div>
              <div className={`sv sv-row sv-${svc.layers[0].status}`}>
                <span style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0 }}>
                  <span className="sv-l">GPU-VM</span>
                  <span className="sv-c mono" style={{ fontWeight: 500 }}>
                    {svc.layers[0].component}
                  </span>
                </span>
                <span className="cap">
                  {gpu ? `${gpu.model} ${gpu.memoryGB}GB · ` : ''}
                  {STATUS_LABEL[svc.layers[0].status]}
                </span>
              </div>
            </div>
          </div>
          <div className="table-wrap">
            <div role="table" aria-label="계층별 상태" className="layer-table">
              <div className="lrow lrow-h" role="row">
                <span role="columnheader">계층</span>
                <span role="columnheader">구성 요소</span>
                <span role="columnheader">포트</span>
                <span role="columnheader">상태</span>
                <span role="columnheader">제어</span>
              </div>
              {svc.layers.map((l, i) => {
                const blocked = canStart(svc, i)
                return (
                  <div key={l.key} className="lrow" role="row">
                    <div role="cell" className="lrow-layer">
                      <span className="no">{i + 1}</span>
                      <span className="lrow-layer-text">
                        <span style={{ fontWeight: 600, fontSize: 13 }}>{l.label}</span>
                        <span className="fw">{FW[l.key]}</span>
                      </span>
                    </div>
                    <div role="cell" className="lrow-comp">
                      <span style={{ fontWeight: 500 }}>{l.component || '—'}</span>
                      <span className="cap">{l.detail}</span>
                      {l.status !== 'running' && l.phase && l.phase !== 'done' && <span className="cap">{PHASE_LABEL[l.phase] ?? l.phase}</span>}
                      {l.error && <span className="hint">{l.error}</span>}
                    </div>
                    <div role="cell" className="mono">
                      {l.port ?? (l.key === 'vm' ? 22 : '—')}
                    </div>
                    <div role="cell">
                      <Badge kind={statusBadge(l.status)}>{STATUS_LABEL[l.status]}</Badge>
                    </div>
                    <div role="cell" className="lrow-ctl">
                      <span className="lrow-btns">
                        <button type="button" className="btn btn-sm btn-go" onClick={() => void run(() => api.layer(svc.id, l.key, 'start'))} disabled={!!blocked} aria-label={`${l.label} 기동`}>
                          기동
                        </button>
                        <button type="button" className="btn btn-sm" onClick={() => void run(() => api.layer(svc.id, l.key, 'stop'))} disabled={!canStop(svc, l)} aria-label={`${l.label} 중지`}>
                          중지
                        </button>
                      </span>
                      {blocked && blocked !== '실행 중' && blocked !== '전환 중' && <span className="hint">{blocked}</span>}
                    </div>
                  </div>
                )
              })}
            </div>
          </div>
          <ServiceFoot tasks={svcTasks.data} />
        </section>

        <div className="svc-side">
          <section className="card side-card" aria-labelledby="h-gpu" {...markStatic}>
            <div className="sec-head">
              <h2 id="h-gpu" className="h2">
                GPU
              </h2>
              <span className="cap">스펙 기준 · 사용률 미수집</span>
            </div>
            <div className="met-line">
              <span>모델</span>
              <span className="mono">{gpu ? `${gpu.model} × ${gpu.count}` : '—'}</span>
            </div>
            <div className="met-line">
              <span>VRAM</span>
              <span className="mono">{gpu ? `${gpu.memoryGB * gpu.count} GB` : '—'}</span>
            </div>
            <div className="met-line">
              <span>vCPU · 메모리</span>
              <span className="mono">{svc.spec ? `${svc.spec.vCPU} · ${svc.spec.memoryGiB} GiB` : '—'}</span>
            </div>
            <div className="met-line">
              <span>시간당 비용</span>
              <span className="mono">{svc.spec ? `$${svc.spec.costPerHour}` : '—'}</span>
            </div>
            <span className="cap">GPU 사용률 · 온도는 Prometheus(DCGM) 연동 후 표시합니다.</span>
          </section>

          <section className="card side-card side-card-tight" aria-labelledby="h-ep" {...mark}>
            <div className="sec-head" style={{ marginBottom: 4 }}>
              <h2 id="h-ep" className="h2">
                Endpoint
              </h2>
              <span className="cap">외부 서비스 연동용</span>
            </div>
            <div className="ep">
              <span className="cap">AI-App Endpoint</span>
              <div className="ep-v">
                <span className="mono">{appEp?.available && appEp.url ? appEp.url : '주소 없음'}</span>
                <Badge kind={appEp?.available ? 'running' : 'stopped'}>{appEp?.available ? '활성' : '비활성'}</Badge>
              </div>
            </div>
            <div className="ep">
              <span className="cap">Model API{modelEp?.apiKind ? ` (${modelEp.apiKind})` : ''}</span>
              <div className="ep-v">
                <span className="mono">{modelEp?.available && modelEp.url ? modelEp.url : '주소 없음'}</span>
                <Badge kind={modelEp?.available ? 'running' : 'stopped'}>{modelEp?.available ? '활성' : '비활성'}</Badge>
              </div>
            </div>
            <div className="ep">
              <span className="cap">모델 이름 (API의 model 값)</span>
              <div className="ep-v">
                <span className="mono">{modelEp?.modelName || modelEp?.modelId || '—'}</span>
              </div>
            </div>
            <div className="ep">
              <span className="cap">API Key</span>
              <div className="ep-v">
                <span className="mono">{key ?? (modelEp?.apiKeyMasked || (modelEp?.apiKind === 'Ollama API' ? '없음 (Ollama는 키 없음)' : '—'))}</span>
                {modelEp?.apiKeyMasked && (
                  <span style={{ display: 'flex', gap: 6, flexShrink: 0 }}>
                    <button type="button" className="btn btn-xs" onClick={() => void copyKey()}>
                      {copied ? '복사됨' : '복사'}
                    </button>
                    {key && (
                      <button type="button" className="btn btn-xs" onClick={() => setShownKey(undefined)}>
                        가리기
                      </button>
                    )}
                  </span>
                )}
              </div>
              {keyError && <span className="hint">{keyError}</span>}
              <span className="cap">키 원문을 클립보드에 복사합니다. 응용에 모델을 등록할 때만 쓰세요. 복사한 기록은 로그에 남습니다.</span>
            </div>
            {(appEp && !appEp.portsOpened) || (modelEp && !modelEp.portsOpened) ? (
              <div className="ep">
                <span className="hint">보안 그룹에 포트가 열리지 않았을 수 있습니다.</span>
              </div>
            ) : null}
          </section>
        </div>
      </div>

      <section className="card log-card" aria-labelledby="h-conn" {...markStatic}>
        <div className="sec-head" style={{ marginBottom: 6 }}>
          <h2 id="h-conn" className="h2">
            {appEp?.appName ? `${appEp.appName} 연결 방법` : 'Model API 사용 방법'}
          </h2>
          <span className="cap">2차 통합 시험(ETRI 환경) 절차 기준</span>
        </div>
        <AppConnect modelEp={modelEp} appEp={appEp} keyText={modelEp?.apiKeyMasked ? '위 Endpoint 칸의 API Key (복사)' : '없음'} />
      </section>

      <section className="card log-card" aria-labelledby="h-log">
        <div className="sec-head" style={{ marginBottom: 6 }}>
          <h2 id="h-log" className="h2">
            배포 로그
          </h2>
          <span className="cap">AI-App 최근 배포 · 단계별 마지막 30줄</span>
        </div>
        {logs.error && <Notice kind="error">로그를 불러오지 못했습니다: {logs.error}</Notice>}
        {(logs.data ?? []).map((lg) => (
          <div key={lg.id} className="log-block" {...(lg.nodes.some((n) => n.steps.some((st) => st.playbook !== '(mock)')) ? src('real') : src('fake', '로그 없음 자리표시'))}>
            <div className="cap mono">
              배포 {lg.id.slice(0, 8)} · {lg.status}
            </div>
            {lg.nodes.flatMap((n) => n.steps).map((st, i) => (
              <details key={`${lg.id}-${i}`} className="log-step">
                <summary>
                  <span className="fw">{st.playbook}</span> <span className="cap">{st.status}</span>
                </summary>
                <pre className="log-pre">{st.output.join('\n')}</pre>
              </details>
            ))}
          </div>
        ))}
        {!logs.loading && (logs.data ?? []).length === 0 && <div className="empty">배포 로그가 없습니다.</div>}
      </section>
    </AppShell>
  )
}
