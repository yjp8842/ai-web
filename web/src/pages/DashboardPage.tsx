import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import AppShell from '../components/AppShell'
import Badge from '../components/Badge'
import Bar from '../components/Bar'
import CspChip from '../components/CspChip'
import Notice from '../components/Notice'
import { isFakeService, src } from '../components/Source'
import { api, errorText } from '../api/client'
import { STATUS_LABEL, cspLabel, fmtClock, fmtCreated, overallBadge, parseTime, statusBadge, taskLabel, taskService } from '../api/labels'
import type { Connection, Instance, Service } from '../api/types'
import { usePoll } from '../api/usePoll'

type CspFilter = 'ALL' | 'aws' | 'azure' | 'gcp'

const CHIPS: { id: CspFilter; label: string }[] = [
  { id: 'ALL', label: '전체' },
  { id: 'aws', label: 'AWS' },
  { id: 'azure', label: 'Azure' },
  { id: 'gcp', label: 'GCP' },
]

const COLUMNS = ['인스턴스', '스펙 / GPU', '상태', 'Runtime · Model · AI-App', '공인 IP', '생성일', '작업']

const CheckIcon = () => (
  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M5 12.5l4.5 4.5L19 7.5" />
  </svg>
)

const PlusIcon = () => (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" aria-hidden="true">
    <path d="M12 5v14M5 12h14" />
  </svg>
)

const SearchIcon = () => (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
    <circle cx="11" cy="11" r="7" />
    <path d="M20 20l-3.5-3.5" />
  </svg>
)

interface Data {
  services: Service[]
  instances: Instance[]
  connections: Connection[]
  touched: Set<string>
}

function gpuText(i: Instance | Service): string {
  const g = i.spec?.gpu
  return g ? `${g.model} × ${g.count} · ${g.memoryGB}GB` : 'GPU 정보 없음'
}

export default function DashboardPage() {
  const navigate = useNavigate()
  const [csp, setCsp] = useState<CspFilter>('ALL')
  const [q, setQ] = useState('')
  const [actionError, setActionError] = useState<string>()

  const poll = usePoll<Data>(async () => {
    const [s, i, c, t] = await Promise.all([api.services(), api.instances(), api.connections(), api.tasks()])
    return { services: s.data, instances: i.data, connections: c.data, touched: new Set(t.data.map((x) => x.serviceId)) }
  }, 5000)

  const services = poll.data?.services ?? []
  const instances = poll.data?.instances ?? []
  const connections = poll.data?.connections ?? []
  const touched = poll.data?.touched ?? new Set<string>()
  const fakeCount = instances.filter((i) => isFakeService(i)).length
  const kpiSrc = fakeCount ? src('calc', `합산 · 가짜 ${fakeCount}개 포함`) : src('calc', '실조회 합산')
  /** Real record, a simulated one, or a real one whose state a mock button changed. */
  const mark = (x: { managedBy?: string; serviceId?: string; id?: string }) => {
    if (isFakeService(x)) return src('fake', '목에서 만든 서비스')
    const id = x.serviceId ?? x.id
    if (id && touched.has(id)) return src('fake', '버튼으로 바뀐 상태')
    return src('real')
  }

  const gpuNodes = instances.filter((i) => i.spec?.gpu)
  const gpuRun = gpuNodes.filter((i) => i.status === 'running')
  const cnt = (p: string) => gpuNodes.filter((i) => i.csp === p).length
  const serving = services.filter((s) => s.layers[0].status === 'running' && s.layers[1].status === 'running').length
  const endpointsOn = services.filter((s) => (s.endpoints ?? []).some((e) => e.kind === 'app' && e.available)).length
  const vramRunning = gpuRun.reduce((a, i) => a + (i.spec?.gpu ? i.spec.gpu.memoryGB * i.spec.gpu.count : 0), 0)
  const vramAll = gpuNodes.reduce((a, i) => a + (i.spec?.gpu ? i.spec.gpu.memoryGB * i.spec.gpu.count : 0), 0)
  const costPerHour = gpuRun.reduce((a, i) => a + (i.spec?.costPerHour ?? 0), 0)

  const connCount = new Map<string, number>()
  for (const c of connections) connCount.set(c.provider, (connCount.get(c.provider) ?? 0) + 1)
  const conns = [...connCount.entries()].sort()

  const query = q.trim().toLowerCase()
  const shown = instances.filter(
    (i) => (csp === 'ALL' || i.csp === csp) && (!query || `${i.nodeId} ${i.spec?.name ?? ''} ${gpuText(i)} ${i.stack}`.toLowerCase().includes(query)),
  )

  const vmAction = async (i: Instance, action: 'start' | 'stop') => {
    if (!i.serviceId) return
    setActionError(undefined)
    try {
      await api.layer(i.serviceId, 'vm', action)
      poll.refresh()
    } catch (e) {
      setActionError(errorText(e))
    }
  }

  return (
    <AppShell
      crumb={['AI-MCMP', '대시보드']}
      title="대시보드"
      subtitle="멀티클라우드 GPU 자원과 AI 서비스 스택(GPU-VM · 추론 서비스 · AI-App) 현황"
      showTime
      actions={
        <>
          <Link className="btn" to="/services">
            서비스 운영
          </Link>
          <Link className="btn btn-primary" to="/deploy">
            <PlusIcon />새 AI 서비스 배포
          </Link>
        </>
      }
    >
      {poll.error && <Notice kind="error">데이터를 불러오지 못했습니다: {poll.error}</Notice>}
      {actionError && <Notice kind="error">{actionError}</Notice>}

      <div className="kpi-row">
        <div className="card kpi" {...kpiSrc}>
          <span className="kpi-l">GPU-VM</span>
          <span className="kpi-v">
            {gpuRun.length}
            <span className="kpi-u"> / {gpuNodes.length}대 실행 중</span>
          </span>
          <span className="cap">
            AWS {cnt('aws')} · Azure {cnt('azure')} · GCP {cnt('gcp')}
          </span>
        </div>
        <div className="card kpi" {...kpiSrc}>
          <span className="kpi-l">서빙 중인 추론 서비스</span>
          <span className="kpi-v">
            {serving}
            <span className="kpi-u"> / {services.length}개 서비스</span>
          </span>
          <span className="cap">Runtime: vLLM, Ollama</span>
        </div>
        <div className="card kpi" {...kpiSrc}>
          <span className="kpi-l">AI-App Endpoint</span>
          <span className="kpi-v">
            {endpointsOn}
            <span className="kpi-u"> 활성</span>
          </span>
          <span className="cap">실행 중 GPU 시간당 ${costPerHour.toFixed(2)}</span>
        </div>
        <div className="card kpi" {...kpiSrc}>
          <span className="kpi-l">GPU 메모리 (실행 중 VM)</span>
          <span className="kpi-v">
            {vramRunning}
            <span className="kpi-u"> / {vramAll} GB</span>
          </span>
          <Bar pct={vramAll ? (vramRunning / vramAll) * 100 : 0} />
          <span className="cap">사용률 지표는 미수집 (1차 범위 밖)</span>
        </div>
      </div>

      <section className="stack-sec" aria-labelledby="h-stack">
        <div className="sec-head">
          <h2 id="h-stack" className="h2">
            AI 서비스 스택
          </h2>
          <span className="cap">배포 순서 GPU-VM → 추론 서비스(Runtime + Model) → AI-App (Endpoint 제공)</span>
        </div>
        {poll.loading && !poll.data && <div className="card empty">불러오는 중…</div>}
        <div className="cards">
          {services.map((s) => {
            const app = (s.endpoints ?? []).find((e) => e.kind === 'app')
            return (
              <article key={s.id} className="card svc-card" {...mark(s)}>
                <div className="svc-card-head">
                  <div className="svc-card-id">
                    <CspChip csp={s.csp} suffix={s.region} />
                    <span className="mono svc-card-name">{s.name}</span>
                    <span className="cap">설명 · {s.description}</span>
                  </div>
                  <Badge kind={overallBadge(s.overall.badge)}>{s.overall.label}</Badge>
                </div>
                <div className="pipe">
                  {s.layers.map((l) => {
                    const done = l.status === 'running'
                    return (
                      <div key={l.key} className={`pipe-row ${done ? 'pr-done' : 'pr-pending'}`}>
                        <span className="pipe-ic" aria-hidden="true">
                          {done && <CheckIcon />}
                        </span>
                        <span className="pipe-l">{l.key === 'vm' ? 'GPU-VM' : l.key === 'inference' ? '추론' : 'AI-App'}</span>
                        <span className="pipe-v mono">{l.key === 'vm' ? `${l.component} · ${gpuText(s)}` : l.component || '—'}</span>
                      </div>
                    )
                  })}
                </div>
                <div className="vram">
                  <div className="vram-head">
                    <span>GPU</span>
                    <span className="mono">{gpuText(s)}</span>
                  </div>
                </div>
                <div className="svc-card-foot">
                  <div className="svc-card-ep">
                    <span className="cap">AI-App Endpoint</span>
                    <span className="mono ellipsis">{app?.available && app.url ? app.url : '주소 없음'}</span>
                  </div>
                  <Link className="btn btn-sm" to={`/services/${encodeURIComponent(s.id)}`}>
                    운영 · 기동
                  </Link>
                </div>
              </article>
            )
          })}
        </div>
      </section>

      <section className="card panel" aria-labelledby="h-inst">
        <div className="panel-head">
          <div className="panel-title">
            <h2 id="h-inst" className="h2">
              인스턴스 목록
            </h2>
            <span className="cap">
              전체 {instances.length}대 · 표시 {shown.length}대
            </span>
          </div>
          <div className="filters">
            <div role="group" aria-label="CSP 필터" className="chips">
              {CHIPS.map((c) => (
                <button key={c.id} type="button" className={`chip${csp === c.id ? ' chip-on' : ''}`} aria-pressed={csp === c.id} onClick={() => setCsp(c.id)}>
                  {c.label}
                </button>
              ))}
            </div>
            <label className="search">
              <SearchIcon />
              <input type="search" placeholder="이름 · 스펙 · 모델 검색" aria-label="인스턴스 검색" value={q} onChange={(e) => setQ(e.target.value)} />
            </label>
          </div>
        </div>
        <div className="table-wrap">
          <div role="table" aria-label="인스턴스 목록" className="table">
            <div className="row row-h" role="row">
              {COLUMNS.map((h) => (
                <span key={h} role="columnheader">
                  {h}
                </span>
              ))}
            </div>
            {shown.map((i) => {
              const busy = i.status === 'starting' || i.status === 'stopping'
              return (
                <div key={`${i.infraId}/${i.nodeId}`} className="row" role="row" {...mark(i)}>
                  <div className="cell" role="cell">
                    <span className="mono" style={{ fontWeight: 500 }}>
                      {i.nodeId}
                    </span>
                    <span className="cell-sub">
                      <CspChip csp={i.csp} />
                      <span className="cap">{i.region}</span>
                    </span>
                  </div>
                  <div className="cell" role="cell">
                    <span className="mono">{i.spec?.name ?? '—'}</span>
                    <span className="cap">{gpuText(i)}</span>
                  </div>
                  <div role="cell">
                    <Badge kind={statusBadge(i.status)}>{STATUS_LABEL[i.status]}</Badge>
                  </div>
                  <div className="cell" role="cell">
                    <span>{i.stack}</span>
                    {i.managedBy && <span className="cap">관리 주체 · {i.managedBy}</span>}
                  </div>
                  <div role="cell" className="mono">
                    {i.publicIp ?? '—'}
                  </div>
                  <div role="cell" className="cap">
                    {fmtCreated(i.createdAt)}
                  </div>
                  <div role="cell" className="cell-actions">
                    {i.serviceId && i.status === 'stopped' && (
                      <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void vmAction(i, 'start')}>
                        시작
                      </button>
                    )}
                    {i.serviceId && i.status === 'running' && (
                      <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void vmAction(i, 'stop')}>
                        중지
                      </button>
                    )}
                    {i.serviceId && (
                      <button type="button" className="btn btn-sm" onClick={() => navigate(`/services/${encodeURIComponent(i.serviceId!)}`)}>
                        상세
                      </button>
                    )}
                  </div>
                </div>
              )
            })}
            {!poll.loading && shown.length === 0 && <div className="empty">조건에 맞는 인스턴스가 없습니다.</div>}
          </div>
        </div>
      </section>

      <div className="grid-2">
        <section className="card half" aria-labelledby="h-conn" {...src('real', '연결 목록을 CSP별로 셈')}>
          <div className="sec-head">
            <h2 id="h-conn" className="h2">
              CSP 연결 상태
            </h2>
            <span className="cap">CSP 연결 설정 (verified)</span>
          </div>
          {conns.map(([p, n]) => (
            <div key={p} className="conn">
              <CspChip csp={p} />
              <span className="mono">{cspLabel(p)} 리전</span>
              <span className="cap">{n}개 연결</span>
              <Badge kind="running">연결됨</Badge>
            </div>
          ))}
          {!poll.loading && conns.length === 0 && <div className="empty">연결 설정이 없습니다.</div>}
        </section>
        <RecentTasks />
      </div>
    </AppShell>
  )
}

function RecentTasks() {
  const poll = usePoll(async () => (await api.tasks()).data, 5000)
  const tasks = (poll.data ?? []).slice(0, 6)
  return (
    <section className="card half" aria-labelledby="h-ev" {...src('fake', '목 작업 기록')}>
      <div className="sec-head">
        <h2 id="h-ev" className="h2">
          최근 포털 작업
        </h2>
        <span className="cap">최근 {tasks.length}건</span>
      </div>
      {tasks.map((t) => (
        <div key={t.id} className="ev">
          <span className="mono cap">{fmtClock(parseTime(t.createdAt))}</span>
          <span>
            <b className="mono">{taskService(t)}</b> · {taskLabel(t.kind)} ·{' '}
            {t.status === 'running' ? '진행 중' : t.status === 'succeeded' ? '완료' : `실패: ${t.error ?? ''}`}
          </span>
        </div>
      ))}
      {tasks.length === 0 && <div className="empty">아직 포털에서 실행한 작업이 없습니다.</div>}
    </section>
  )
}
