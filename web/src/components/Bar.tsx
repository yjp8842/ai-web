export default function Bar({ pct, className }: { pct: number; className?: string }) {
  const w = Math.max(0, Math.min(100, pct))
  return (
    <div className={`bar${className ? ` ${className}` : ''}`} aria-hidden="true">
      <div className="bar-f" style={{ width: `${w}%` }} />
    </div>
  )
}
