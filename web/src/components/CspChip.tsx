import { cspLabel } from '../api/labels'

export default function CspChip({ csp, suffix }: { csp: string; suffix?: string }) {
  const label = cspLabel(csp)
  return (
    <span className={`csp csp-${label}`}>
      <span className="dot" aria-hidden="true" />
      {label}
      {suffix ? ` · ${suffix}` : ''}
    </span>
  )
}
