import Badge from './Badge'
import { PHASE_LABEL } from '../api/labels'
import type { Step, Task } from '../api/types'

const CheckIcon = () => (
  <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="3.2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
    <path d="M5 12.5l4.5 4.5L19 7.5" />
  </svg>
)

const STATUS_TEXT: Record<Step['status'], string> = { done: '완료', busy: '진행 중', failed: '실패', wait: '대기' }

/** The steps of a BFF task with the AI-App phase of the busy step. Without a
 * task, `planned` shows the steps the deployment will go through, all waiting. */
export default function TaskSteps({ task, planned }: { task?: Task; planned?: Step[] }) {
  const steps = task?.steps ?? planned ?? []
  return (
    <>
      {steps.map((s, i) => (
        <div key={s.key} className="stg">
          <span aria-hidden="true">
            {s.status === 'done' && (
              <span className="ic ic-done">
                <CheckIcon />
              </span>
            )}
            {s.status === 'busy' && <span className="ic ic-busy" />}
            {s.status === 'wait' && <span className="ic ic-wait" />}
            {s.status === 'failed' && <span className="ic ic-fail">!</span>}
          </span>
          <div className="stg-body">
            <span className="stg-title">
              {i + 1}. {s.label}
            </span>
            {s.detail && (
              <span className="cap mono" style={{ overflowWrap: 'anywhere' }}>
                {s.detail}
              </span>
            )}
            {s.via && <span className="cap">{s.via}</span>}
            {s.status === 'busy' && s.phase && (
              <span className="cap">
                {PHASE_LABEL[s.phase] ?? s.phase}
                {s.currentTask ? ` · ${s.currentTask}` : ''}
              </span>
            )}
          </div>
          <Badge kind={s.status === 'done' ? 'running' : s.status === 'busy' ? 'starting' : s.status === 'failed' ? 'no' : 'pending'}>
            {STATUS_TEXT[s.status]}
          </Badge>
        </div>
      ))}
      {task?.status === 'failed' && task.error && <div className="msg m-no">{task.error}</div>}
    </>
  )
}
