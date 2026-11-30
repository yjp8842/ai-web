import { useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import AppShell from '../components/AppShell'
import Badge from '../components/Badge'
import CspChip from '../components/CspChip'
import Notice from '../components/Notice'
import { isFakeModel, src } from '../components/Source'
import TaskSteps from '../components/TaskSteps'
import { api, errorText } from '../api/client'
import { FIT_LABEL, cspLabel, fallbackChain, fitBadge } from '../api/labels'
import type { App, Fit, FitResult, Model, SpecInfo, Step } from '../api/types'
import { usePoll } from '../api/usePoll'

/** Stacks taken from the 2차 통합 시험 구성; each maps to catalog IDs. */
const PRESETS = [
  { label: '임베딩 · RAG 앱 스택', desc: '문서 임베딩 · RAG 앱', provider: 'aws', model: 'qwen3-embedding-0.6b', artifact: 'hf-bf16', runtime: 'vllm', app: 'dify' },
  { label: '멀티모달 채팅 스택', desc: '멀티모달 채팅 (Vision LLM)', provider: 'azure', model: 'qwen3-vl-8b', artifact: 'ollama-gguf', runtime: 'ollama', app: 'open-webui' },
  { label: 'LLM 에이전트 스택', desc: 'LLM 에이전트 워크플로', provider: 'gcp', model: 'ministral-3-8b', artifact: 'hf-fp8', runtime: 'vllm', app: 'langflow' },
]

const FIT_MSG: Record<Fit, string> = {
  ok: 'GPU 메모리에 여유가 있어 안정적으로 서빙할 수 있습니다.',
  tight: 'KV 캐시 여유가 적습니다. vLLM이면 --max-model-len을 줄이거나 더 큰 GPU를 고르세요.',
  no: '모델이 GPU 메모리를 넘습니다. 더 큰 GPU를 고르거나 양자화(Ollama) 아티팩트를 고르세요.',
  unknown: '모델 크기 정보가 없어 적합도를 판정하지 못했습니다. 배포는 가능하지만 확인이 필요합니다.',
}

const RUNTIME_NAME: Record<string, string> = { vllm: 'vLLM', ollama: 'Ollama' }
const RUNTIME_DESC: Record<string, string> = {
  vllm: 'OpenAI 호환 API · 고처리량 서빙 · 원본 · FP8 가중치',
  ollama: 'GGUF 양자화 모델 · 적은 VRAM으로 경량 서빙',
}
const rtName = (id?: string) => (id ? (RUNTIME_NAME[id] ?? id) : '—')

/** Whether the application can use the runtime (catalog `runtimes`, none = any). */
const appFits = (a: App | undefined, runtime?: string) => !runtime || !a?.runtimes?.length || a.runtimes.includes(runtime)

interface Row {
  m: Model
  /** Missing when the model has no artifact for the chosen runtime. */
  c?: Choice
  fit?: FitResult
  size?: number
  precision?: string
  /** Why the row cannot be chosen. */
  off?: string
  /** Browsing before a spec and runtime are chosen: the artifact and the runtimes it runs on. */
  artifactId?: string
  runtimes?: string
  /** Last time AI-App brought this artifact up on a node (runtimes[].verifiedAt). */
  verifiedAt?: string
}

/** The latest verifiedAt of the artifact, for the chosen runtime when given. */
function lastVerified(rts: { runtimeId: string; verifiedAt?: string }[], runtime?: string): string | undefined {
  return rts
    .filter((r) => r.verifiedAt && (!runtime || r.runtimeId === runtime))
    .map((r) => r.verifiedAt!)
    .sort()
    .at(-1)
}

/** "11/17 배포 성공" in the viewer's time zone. */
function verifiedLabel(at?: string): string | undefined {
  if (!at) return undefined
  const d = new Date(at)
  if (Number.isNaN(d.getTime())) return undefined
  return `${d.getMonth() + 1}/${d.getDate()} 배포 성공`
}

const BROWSE_MSG = 'GPU 스펙과 Runtime을 고르면 선택할 수 있습니다'

interface Choice {
  modelId: string
  artifactId: string
  runtimeId: string
}

const key = (c: Choice) => `${c.modelId}|${c.artifactId}|${c.runtimeId}`

function newKey(): string {
  return `ui-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
}

export default function DeployPage() {
  const navigate = useNavigate()
  const [name, setName] = useState('ai-svc-new-01')
  const [desc, setDesc] = useState('')
  // Every choice starts empty; the user picks CSP, spec, runtime, model and app.
  const [provider, setProvider] = useState<string>()
  const [specId, setSpecId] = useState('')
  const [runtime, setRuntime] = useState<string>()
  const [choice, setChoice] = useState<Choice>()
  // undefined until the user picks; '' is the explicit "없음" (model API only).
  const [app, setApp] = useState<string>()
  const [secret, setSecret] = useState('')
  const [q, setQ] = useState('')
  // On: only models the chosen runtime can run are listed (AI-App filters by runtimeId).
  const [runnableOnly, setRunnableOnly] = useState(true)
  const [taskId, setTaskId] = useState<string>()
  const [submitError, setSubmitError] = useState<string>()
  const idem = useRef(newKey())

  const specs = usePoll(async () => (await api.specs()).data, 0)
  const apps = usePoll(async () => (await api.apps()).data, 0)
  const runtimes = usePoll(async () => (await api.runtimes()).data, 0)
  const providerSpecs = (specs.data ?? []).filter((s) => s.provider === provider)
  const spec: SpecInfo | undefined = providerSpecs.find((s) => s.id === specId)
  // The catalog is always listed so models can be browsed first; the spec,
  // when chosen, adds the VRAM fit of each artifact.
  const runtimeFilter = runnableOnly ? runtime : undefined
  const models = usePoll(async () => await api.allModels({ specId: spec?.id, runtimeId: runtimeFilter, q, deployable: true }), 0, [spec?.id, runtimeFilter, q])
  const hasSpec = !!spec
  const browsing = !hasSpec || !runtime
  const task = usePoll(async () => (taskId ? (await api.task(taskId)).data : undefined), taskId ? 1500 : 0, [taskId])

  // Models for the chosen runtime: a row per artifact that runs on it, and one
  // disabled row for a model that has none, so the runtime decides what can be picked.
  const rows = useMemo(() => {
    const ok: Row[] = []
    const tooBig: Row[] = []
    const unsupported: Row[] = []
    if (!hasSpec || !runtime) {
      // Browse: every artifact with the runtimes it runs on, none selectable yet.
      for (const m of models.data?.data ?? []) {
        for (const a of m.artifacts) {
          ok.push({ m, artifactId: a.id, size: a.sizeGiB, precision: a.precision, off: BROWSE_MSG, runtimes: a.runtimes.map((r) => rtName(r.runtimeId)).join(' · '), verifiedAt: lastVerified(a.runtimes) })
        }
      }
      return ok
    }
    for (const m of models.data?.data ?? []) {
      const arts = m.artifacts.filter((a) => a.runtimes.some((r) => r.runtimeId === runtime))
      if (arts.length === 0) {
        // Only listed with the filter off; it has nothing the runtime can run.
        const others = [...new Set(m.artifacts.flatMap((a) => a.runtimes.map((r) => rtName(r.runtimeId))))]
        unsupported.push({ m, off: `${rtName(runtime)}에서 실행할 아티팩트가 없습니다${others.length ? ` (${others.join(' · ')} 전용)` : ''}` })
        continue
      }
      for (const a of arts) {
        const fit = m.fits?.[`${a.id}/${runtime}`]
        const row: Row = { m, c: { modelId: m.id, artifactId: a.id, runtimeId: runtime }, fit, size: a.sizeGiB, precision: a.precision, verifiedAt: lastVerified(a.runtimes, runtime) }
        // The one reason a listed model cannot be chosen: it does not fit the GPU.
        if (fit?.fit === 'no') tooBig.push({ ...row, off: fit.reason || 'GPU 메모리 부족' })
        else ok.push(row)
      }
    }
    return [...ok, ...tooBig, ...unsupported]
  }, [models.data, runtime, hasSpec])
  const appInfo = (apps.data ?? []).find((a) => a.name === app)

  const selected = rows.find((r) => r.c && !r.off && choice && key(r.c) === key(choice))
  const fit: Fit = selected?.fit?.fit ?? 'unknown'
  const running = task.data?.status === 'running'
  const lock = !!taskId && task.data?.status !== 'failed'
  const nameOk = /^[a-z][a-z0-9-]{2,39}$/.test(name)
  const needSecret = app === 'langflow'
  // The steps the BFF will run (CreateSteps), shown before the deployment starts.
  const planned: Step[] = [
    { key: 'vm', label: 'GPU-VM 생성', status: 'wait', via: 'AI-Infra FW', detail: spec ? `${spec.name}${spec.gpu ? ` · ${spec.gpu.model} ${spec.gpu.memoryGB}GB` : ''}` : undefined },
    { key: 'runtime', label: 'Runtime 설치 · 기동', status: 'wait', via: 'AI-App FW', detail: runtime ? `${rtName(runtime)} :${runtimes.data?.find((r) => r.id === runtime)?.port ?? ''}` : undefined },
    { key: 'model', label: 'Model 배포 · 로드', status: 'wait', via: 'AI-App FW', detail: choice?.modelId },
    // Only with an application, as the BFF does (CreateSteps).
    ...(app ? [{ key: 'app', label: 'AI-App 배포 · Endpoint 발급', status: 'wait' as const, via: 'AI-App FW', detail: app }] : []),
  ]
  const deployOff = lock || !provider || !spec || !runtime || !selected || app === undefined || fit === 'no' || !nameOk || (needSecret && !secret) || (!!app && !appFits(appInfo, runtime))

  // A runtime change keeps the later choices only when they still work with it.
  const pickRuntime = (id: string) => {
    setRuntime(id)
    if (choice && choice.runtimeId !== id) setChoice(undefined)
    if (app && !appFits((apps.data ?? []).find((a) => a.name === app), id)) setApp(undefined)
  }

  const applyPreset = (p: (typeof PRESETS)[number]) => {
    setProvider(p.provider)
    setSpecId((specs.data ?? []).find((s) => s.provider === p.provider)?.id ?? '')
    setRuntime(p.runtime)
    setChoice({ modelId: p.model, artifactId: p.artifact, runtimeId: p.runtime })
    setApp(p.app)
    setDesc(p.desc)
    setQ('')
    setName(`ai-svc-${p.provider}-${Math.floor(Date.now() / 1000) % 1000}`)
  }

  const deploy = async () => {
    if (deployOff || !spec || !choice) return
    setSubmitError(undefined)
    try {
      const r = await api.createService(
        { name, description: desc, specId: spec.id, modelId: choice.modelId, artifactId: choice.artifactId, runtimeId: choice.runtimeId, appName: app || undefined, appSecret: needSecret ? secret : undefined },
        idem.current,
      )
      setTaskId(r.data.id)
    } catch (e) {
      setSubmitError(errorText(e))
    }
  }

  const reset = () => {
    setTaskId(undefined)
    setSubmitError(undefined)
    idem.current = newKey()
    setName(`ai-svc-new-${Math.floor(Date.now() / 1000) % 1000}`)
    setSecret('')
  }

  // 초기화: every field back to how the page opens. Kept off while a
  // deployment runs, so the running task is not lost from view.
  const resetAll = () => {
    reset()
    setName('ai-svc-new-01')
    setDesc('')
    setProvider(undefined)
    setSpecId('')
    setRuntime(undefined)
    setChoice(undefined)
    setApp(undefined)
    setQ('')
    setRunnableOnly(true)
  }

  const providers = [...new Set((specs.data ?? []).map((s) => s.provider))]

  return (
    <AppShell
      crumb={['AI-MCMP', 'AI 서비스', '신규 배포']}
      title="AI 서비스 배포"
      subtitle="GPU-VM을 만들고, 그 GPU에 맞는 추론 서비스(Runtime + Model)와 AI-App을 한 번에 올립니다."
      actions={
        <button type="button" className="btn" onClick={resetAll} disabled={running} title={running ? '배포가 끝난 뒤 초기화할 수 있습니다' : '입력한 내용을 모두 지웁니다'}>
          초기화
        </button>
      }
    >
      {specs.error && <Notice kind="error">GPU 스펙을 불러오지 못했습니다: {specs.error}</Notice>}

      <section className="card sec sec-tight" aria-labelledby="h-pre" {...src('fake', '화면 고정값')}>
        <div className="sec-h">
          <h2 id="h-pre" className="sec-t sec-t-sm">
            구성 템플릿으로 시작
          </h2>
          <span className="cap">2차 통합 시험에서 검증된 스택을 불러와 폼을 채웁니다</span>
        </div>
        <div className="grid3">
          {PRESETS.map((p) => (
            <button key={p.label} type="button" className="preset" disabled={lock} onClick={() => applyPreset(p)}>
              <CspChip csp={p.provider} />
              <span style={{ fontSize: 13, fontWeight: 600 }}>{p.label}</span>
              <span className="cap mono">
                {p.app} · {p.runtime} · {p.model}
              </span>
            </button>
          ))}
        </div>
      </section>

      <div className="deploy-grid">
        <div className="deploy-form">
          <section className="card sec" aria-labelledby="h-s1">
            <div className="sec-h">
              <h2 id="h-s1" className="sec-t">
                <span className="num">1</span>GPU-VM
              </h2>
              <span className="fw">AI-Infra FW</span>
            </div>
            <div className="field">
              <label className="lbl" htmlFor="svc-name">
                서비스 이름 <span className="cap">(소문자 · 숫자 · '-', 3~40자. VM 이름으로도 쓰입니다)</span>
              </label>
              <input id="svc-name" className="inp mono" value={name} onChange={(e) => setName(e.target.value)} disabled={lock} aria-invalid={!nameOk} />
              {!nameOk && <span className="hint">이름 규칙에 맞지 않습니다</span>}
            </div>
            <div className="field">
              <label className="lbl" htmlFor="svc-desc">
                설명 <span className="cap">(선택)</span>
              </label>
              <input id="svc-desc" className="inp" value={desc} onChange={(e) => setDesc(e.target.value)} disabled={lock} placeholder="서비스 용도를 한 줄로 적어 주세요" />
            </div>
            <div className="field">
              <span className="lbl" id="l-csp">
                CSP
              </span>
              <div className="grid3" role="group" aria-labelledby="l-csp">
                {providers.map((p) => (
                  <button key={p} type="button" className={`opt${provider === p ? ' opt-on' : ''}`} aria-pressed={provider === p} disabled={lock} onClick={() => { setProvider(p); setSpecId('') }}>
                    <CspChip csp={p} />
                    <span className="cap">{(specs.data ?? []).filter((s) => s.provider === p).length}개 스펙</span>
                  </button>
                ))}
              </div>
            </div>
            <div className="field">
              <span className="lbl" id="l-gpu">
                GPU 인스턴스 스펙
              </span>
              <div className="grid3" role="group" aria-labelledby="l-gpu">
                {providerSpecs.map((s) => (
                  <button key={s.id} type="button" {...src('real')} className={`opt opt-gpu${spec?.id === s.id ? ' opt-on' : ''}`} aria-pressed={spec?.id === s.id} disabled={lock} onClick={() => setSpecId(s.id)}>
                    <span className="mono" style={{ fontSize: 11.5, fontWeight: 500 }}>
                      {s.name}
                    </span>
                    <span className="opt-title">
                      <span className="opt-big">{s.gpu ? s.gpu.memoryGB * s.gpu.count : 0}GB</span>
                      <span className="cap">VRAM</span>
                    </span>
                    <span style={{ fontSize: 12 }}>
                      {s.gpu?.model} × {s.gpu?.count}
                    </span>
                    <span className="cap">
                      {s.vCPU} vCPU · {s.memoryGiB} GiB · ${s.costPerHour}/h · {s.region}
                    </span>
                    {s.availability !== 'Available' && <Badge kind="tight">{s.availability}</Badge>}
                    {!!s.fallbacks?.length && (
                      <span className="cap">
                        {s.fallbacks.includes(s.id) ? `시도 순서: ${fallbackChain(s)} (리전마다 다른 zone 먼저)` : `재고 없으면 다른 zone, 그다음 ${fallbackChain(s)}`}
                      </span>
                    )}
                  </button>
                ))}
              </div>
              {!provider && <span className="cap">CSP를 먼저 고르세요.</span>}
              <span className="cap">1차에서는 통합 VM에서 검증된 스펙만 보여 줍니다. 전체 스펙 추천(recommendSpec)은 협의 후 연결합니다.</span>
            </div>
          </section>

          <section className="card sec" aria-labelledby="h-s2">
            <div className="sec-h">
              <h2 id="h-s2" className="sec-t">
                <span className="num">2</span>Runtime
              </h2>
              <span className="fw">AI-App FW</span>
            </div>
            {runtimes.error && <Notice kind="error">런타임 목록을 불러오지 못했습니다: {runtimes.error}</Notice>}
            <div className="grid2" role="group" aria-labelledby="h-s2">
              {[...(runtimes.data ?? [])].sort((a, b) => Number(b.id === 'vllm') - Number(a.id === 'vllm')).map((r) => (
                <button key={r.id} type="button" {...src('real')} className={`opt${runtime === r.id ? ' opt-on' : ''}`} aria-pressed={runtime === r.id} disabled={lock} onClick={() => pickRuntime(r.id)}>
                  <span className="opt-title">
                    <span style={{ fontSize: 14, fontWeight: 600 }}>{rtName(r.id)}</span>
                    <span className="cap mono">:{r.port}</span>
                  </span>
                  <span className="cap">{RUNTIME_DESC[r.id] ?? r.image}</span>
                </button>
              ))}
            </div>
          </section>

          <section className="card sec" aria-labelledby="h-s3">
            <div className="sec-h">
              <h2 id="h-s3" className="sec-t">
                <span className="num">3</span>Model
              </h2>
              <div style={{ display: 'flex', alignItems: 'center', gap: 12, flexWrap: 'wrap' }}>
                <label className="tgl tgl-sm">
                  <input type="checkbox" checked={runnableOnly} onChange={(e) => setRunnableOnly(e.target.checked)} />
                  선택한 Runtime으로 올릴 수 있는 모델만
                </label>
                <span className="fw">AI-App FW</span>
              </div>
            </div>
            <label className="search" style={{ maxWidth: 360 }}>
              <input type="search" placeholder="모델 이름 검색" aria-label="모델 검색" value={q} onChange={(e) => setQ(e.target.value)} />
            </label>
            <div className="info info-between">
              {browsing ? (
                <span>
                  둘러보기: <b>GPU 스펙</b>과 <b>Runtime</b>을 고르면 VRAM 적합도를 판정하고 모델을 고를 수 있습니다
                </span>
              ) : (
                <span>
                  선택한 GPU <b className="mono">{spec?.gpu ? `${spec.gpu.model} ${spec.gpu.memoryGB * spec.gpu.count}GB` : '—'}</b> · Runtime <b>{rtName(runtime)}</b> 기준
                </span>
              )}
              <span className="cap">
                {browsing
                  ? `카탈로그 ${models.data?.meta.total ?? 0}개 중 ${new Set(rows.map((r) => r.m.id)).size}개 표시`
                  : [
                      `선택 가능 ${rows.filter((r) => !r.off).length}`,
                      `VRAM 부족 ${rows.filter((r) => r.c && r.off).length}`,
                      ...(runnableOnly ? [] : [`미지원 ${rows.filter((r) => !r.c && !r.artifactId).length}`]),
                    ].join(' · ')}
              </span>
            </div>
            {models.error && <Notice kind="error">모델 목록을 불러오지 못했습니다: {models.error}</Notice>}
            <div className="table-wrap model-scroll">
              <div role="radiogroup" aria-labelledby="h-s3" className="model-table">
                <div className="mrow-h" aria-hidden="true">
                  <span />
                  <span>모델</span>
                  <span>아티팩트</span>
                  <span>크기</span>
                  <span>적합도</span>
                </div>
                {rows.map((r) => {
                  const on = !!choice && !!r.c && key(r.c) === key(choice)
                  const f = r.fit?.fit ?? 'unknown'
                  return (
                    <button key={r.c ? key(r.c) : `${r.m.id}|${r.artifactId ?? 'none'}`} type="button" {...(isFakeModel(r.m) ? src('fake', '문서 기반 시드') : src('real'))} role="radio" className={`mrow${on ? ' mrow-on' : ''}`} aria-checked={on} disabled={!!r.off || lock} onClick={() => r.c && setChoice(r.c)} title={r.off ?? r.fit?.reason}>
                      <span className="radio" aria-hidden="true" />
                      <span style={{ minWidth: 0 }}>
                        <span style={{ fontWeight: 600 }}>{r.m.name}</span>
                        {verifiedLabel(r.verifiedAt) && <span className="cap verified-at"> · {verifiedLabel(r.verifiedAt)}</span>}
                      </span>
                      <span className="mono" style={{ fontSize: 11.5 }}>
                        {r.c || r.artifactId ? `${r.c?.artifactId ?? r.artifactId}${r.precision ? ` · ${r.precision}` : ''}` : '—'}
                        {r.runtimes && <span className="cap"> ({r.runtimes})</span>}
                      </span>
                      <span className="mono" style={{ fontSize: 11.5 }}>
                        {r.size !== undefined ? `${r.size} GiB` : r.c || r.artifactId ? '모름' : '—'}
                      </span>
                      <span>{r.c ? <Badge kind={fitBadge(f)}>{FIT_LABEL[f]}</Badge> : r.artifactId ? <span className="cap">—</span> : <Badge kind="pending">{rtName(runtime)} 미지원</Badge>}</span>
                    </button>
                  )
                })}
                {!models.loading && rows.length === 0 && <div className="empty">조건에 맞는 모델이 없습니다.</div>}
              </div>
            </div>
            <span className="cap">적합도 = (아티팩트 크기 + 여유분 vLLM 4GB · Ollama 1.5GB) ÷ GPU VRAM. 0.8 이하 적합, 0.95 이하 빠듯함. VRAM이 부족한 모델은 고를 수 없습니다. 위의 체크를 끄면 고른 Runtime에서 돌지 않는 모델도 목록에 보입니다.</span>
          </section>

          <section className="card sec" aria-labelledby="h-s4">
            <div className="sec-h">
              <h2 id="h-s4" className="sec-t">
                <span className="num">4</span>AI-App · Endpoint
              </h2>
              <span className="fw">AI-App FW</span>
            </div>
            <div className="grid3 grid3-narrow" role="group" aria-labelledby="h-s4">
              {[...(apps.data ?? []), undefined].map((a) => {
                const id = a?.name ?? ''
                const fits = appFits(a, runtime)
                const ports = a?.versions[a.versions.length - 1]?.ports ?? []
                return (
                  <button key={id || 'none'} type="button" {...(a ? src('real') : src('fake', '화면 고정값'))} className={`opt${app === id ? ' opt-on' : ''}`} aria-pressed={app === id} disabled={lock || !fits} onClick={() => setApp(id)} title={fits ? undefined : `${a?.runtimes?.map(rtName).join(' · ')} 런타임에서만 쓸 수 있습니다`}>
                    <span className="opt-title">
                      <span style={{ fontSize: 14, fontWeight: 600 }}>{id || '없음'}</span>
                      {ports.length > 0 && <span className="cap mono">:{ports.join(',')}</span>}
                    </span>
                    <span className="cap">{!a ? 'Model API만 노출' : fits ? '응용 카탈로그' : `${a.runtimes?.map(rtName).join(' · ')} 전용 · ${rtName(runtime)}에서 불가`}</span>
                  </button>
                )
              })}
            </div>
            {needSecret && (
              <div className="field">
                <label className="lbl" htmlFor="lf-secret">
                  Langflow 관리자 비밀번호 <span className="cap">(AI-App에만 전달되고 포털에는 저장하지 않습니다. 다시 배포할 때 같은 값이 필요합니다)</span>
                </label>
                <input id="lf-secret" type="password" autoComplete="new-password" className="inp" value={secret} onChange={(e) => setSecret(e.target.value)} disabled={lock} />
              </div>
            )}
          </section>
        </div>

        <aside className="deploy-aside" aria-labelledby="h-sum">
          <section className="card sec" style={{ gap: 14 }}>
            <h2 id="h-sum" className="h2">
              배포 구성 요약
            </h2>
            <dl className="kv-list">
              <div className="kv">
                <dt>서비스</dt>
                <dd className="mono">{name || '—'}</dd>
              </div>
              <div className="kv">
                <dt>설명</dt>
                <dd>{desc.trim() || '—'}</dd>
              </div>
              <div className="kv">
                <dt>CSP · 리전</dt>
                <dd>
                  {provider ? cspLabel(provider) : '—'} · <span className="mono">{spec?.region ?? '—'}</span>
                </dd>
              </div>
              <div className="kv">
                <dt>GPU-VM</dt>
                <dd className="mono">{spec?.name ?? '—'}</dd>
              </div>
              <div className="kv">
                <dt>GPU</dt>
                <dd>{spec?.gpu ? `${spec.gpu.model} × ${spec.gpu.count} · ${spec.gpu.memoryGB}GB` : '—'}</dd>
              </div>
              <div className="kv">
                <dt>Runtime</dt>
                <dd>{rtName(runtime)}</dd>
              </div>
              <div className="kv">
                <dt>Model</dt>
                <dd>{choice?.modelId ?? '모델을 고르세요'}</dd>
              </div>
              <div className="kv">
                <dt>AI-App</dt>
                <dd>{app === undefined ? '앱을 고르세요' : app || '없음'}</dd>
              </div>
            </dl>
            <div className="fit-block" {...src('calc', 'BFF 판정')}>
              <div className="fit-head">
                <span className="lbl">GPU 메모리 적합도</span>
                <Badge kind={fitBadge(fit)}>{FIT_LABEL[fit]}</Badge>
              </div>
              <div className="gauge">
                <div className={`g-${fit === 'unknown' ? 'tight' : fit}`} style={{ width: `${Math.min(100, Math.round((selected?.fit?.ratio ?? 0) * 100))}%` }} />
              </div>
              <div className="fit-scale cap">
                <span>필요 ~{selected?.fit?.requiredGiB?.toFixed(1) ?? '?'}GB</span>
                <span>GPU {selected?.fit?.gpuGiB ?? spec?.gpu?.memoryGB ?? '?'}GB</span>
              </div>
              <div className={`msg m-${fit === 'unknown' ? 'tight' : fit}`}>{selected?.fit?.reason ? `${FIT_MSG[fit]} (${selected.fit.reason})` : FIT_MSG[fit]}</div>
            </div>
            {submitError && <Notice kind="error">{submitError}</Notice>}
            <button type="button" className="btn btn-primary btn-block" onClick={() => void deploy()} disabled={deployOff}>
              {!taskId ? '배포 시작' : running ? '배포 진행 중' : task.data?.status === 'succeeded' ? '배포 완료' : '배포 실패'}
            </button>
          </section>

          <section className="card sec" aria-labelledby="h-prog" style={{ gap: 4 }} {...src('fake', '시뮬레이션')}>
            <div className="prog-head">
              <h2 id="h-prog" className="h2" style={{ fontSize: 14 }}>
                배포 진행
              </h2>
              <span className="cap">{!task.data ? '배포 시작 전' : `${task.data.steps.filter((s) => s.status === 'done').length} / ${task.data.steps.length} 단계`}</span>
            </div>
            <TaskSteps task={task.data} planned={planned} />
            {task.error && <Notice kind="warn">진행 상태를 읽지 못했습니다: {task.error}</Notice>}
            {task.data && task.data.status !== 'running' && (
              <div className={task.data.status === 'succeeded' ? 'done-box' : 'msg m-no'} style={{ marginTop: 10 }}>
                <span className={task.data.status === 'succeeded' ? 'done-title' : ''}>{task.data.status === 'succeeded' ? '배포 완료 · Endpoint 발급됨' : '배포가 끝나지 못했습니다'}</span>
                <div className="actions" style={{ marginTop: 8 }}>
                  {task.data.status === 'succeeded' && (
                    <button type="button" className="btn btn-primary" onClick={() => navigate(`/services/${encodeURIComponent(task.data!.serviceId)}`)}>
                      서비스 운영으로 이동
                    </button>
                  )}
                  <button type="button" className="btn" onClick={reset}>
                    새로 구성
                  </button>
                </div>
              </div>
            )}
          </section>
        </aside>
      </div>
    </AppShell>
  )
}
