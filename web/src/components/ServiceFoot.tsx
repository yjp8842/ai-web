import { useEffect, useState } from 'react'
import { fmtDur, parseTime, taskLabel } from '../api/labels'
import type { Step, Task } from '../api/types'

const TASK_STATUS: Record<Task['status'], string> = { running: '진행 중', succeeded: '완료', failed: '실패' }
/** Short names for the legend; the full step label is in its tooltip. */
const SHORT: Record<string, string> = { vm: 'GPU-VM', runtime: 'Runtime', model: 'Model', inference: '추론 서비스', app: 'AI-App' }

const clock = (ms?: number) =>
  ms === undefined ? '—' : new Date(ms).toLocaleTimeString('ko-KR', { hour: '2-digit', minute: '2-digit', hour12: false })

/** Seconds a step took; a busy step counts up to now, a waiting one is zero. */
function stepSeconds(s: Step, now: number): number {
  const a = parseTime(s.startedAt)
  if (a === undefined) return 0
  const b = parseTime(s.finishedAt) ?? (s.status === 'busy' ? now : undefined)
  return b === undefined ? 0 : Math.max(0, (b - a) / 1000)
}

function stepTime(s: Step, sec: number): string {
  if (s.status === 'wait') return '대기'
  const t = sec > 0 ? fmtDur(sec) : '—'
  if (s.status === 'busy') return `${t} …`
  if (s.status === 'failed') return `${t} 실패`
  return t
}

/** The bottom of the layer card: the service's latest task, step by step
 * with how long each took. The BFF keeps tasks in memory only, so after a
 * restart it is empty until the next task. */
export default function ServiceFoot({ tasks }: { tasks?: Task[] }) {
  // The clock for a running step, ticking every 5s.
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), 5000)
    return () => clearInterval(t)
  }, [])

  const last = [...(tasks ?? [])].sort((a, b) => (parseTime(b.createdAt) ?? 0) - (parseTime(a.createdAt) ?? 0))[0]
  if (!last) {
    return (
      <div className="svc-foot">
        <span className="foot-title">최근 작업</span>
        <span className="cap">배포 · 기동 · 중지 · 삭제를 하면 단계별 소요 시간이 여기에 나옵니다.</span>
      </div>
    )
  }
  const start = parseTime(last.createdAt)
  const end = parseTime(last.finishedAt) ?? (last.status === 'running' ? now : undefined)
  const rows = last.steps.map((s) => ({ s, sec: stepSeconds(s, now) }))
  const timed = rows.filter((r) => r.sec > 0)

  return (
    <div className="svc-foot">
      <div className="foot-head">
        <span className="foot-title">최근 작업</span>
        <span className="cap">
          {taskLabel(last.kind)} · {TASK_STATUS[last.status]} · {clock(start)}–{last.status === 'running' ? '' : clock(end)}
          {start !== undefined && end !== undefined && <> · 총 <b className="mono">{fmtDur((end - start) / 1000)}</b></>}
        </span>
      </div>
      <div className="tl-bar" role="img" aria-label="단계별 소요 시간">
        {timed.map((r) => (
          <span key={r.s.key} className={`tl-seg tl-${r.s.key} tl-st-${r.s.status}`} style={{ flexGrow: r.sec }} title={`${r.s.label} · ${fmtDur(r.sec)}`} />
        ))}
      </div>
      <ol className="tl-legend">
        {rows.map((r) => (
          <li key={r.s.key} className={r.s.status === 'failed' ? 'tl-failed' : undefined} title={r.s.label}>
            <span className={`tl-dot tl-${r.s.key}`} aria-hidden="true" />
            <span className="tl-name">{SHORT[r.s.key] ?? r.s.label}</span>
            <span className="tl-dur mono">{stepTime(r.s, r.sec)}</span>
          </li>
        ))}
      </ol>
    </div>
  )
}
