import type { ReactNode } from 'react'

export type BadgeKind = 'running' | 'starting' | 'stopping' | 'stopped' | 'pending' | 'ok' | 'tight' | 'no'

export default function Badge({ kind, children }: { kind: BadgeKind; children: ReactNode }) {
  return <span className={`badge b-${kind}`}>{children}</span>
}
