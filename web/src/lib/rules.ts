const pad = (n: number) => String(n).padStart(2, '0')

/** 상단 바 기준 시각 (YYYY-MM-DD HH:mm) */
export function nowMinute(): string {
  const d = new Date()
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}
