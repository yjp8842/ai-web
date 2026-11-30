import type { BadgeKind } from '../components/Badge'
import type { Fit, LayerStatus } from './types'

export const STATUS_LABEL: Record<LayerStatus, string> = {
  running: '실행 중',
  starting: '기동 중',
  stopping: '중지 중',
  stopped: '중지됨',
  failed: '실패',
  missing: '없음',
}

export function statusBadge(s: LayerStatus): BadgeKind {
  if (s === 'failed') return 'no'
  if (s === 'missing') return 'pending'
  return s
}

export function overallBadge(b: string): BadgeKind {
  if (b === 'failed') return 'no'
  if (b === 'running' || b === 'starting' || b === 'stopped' || b === 'pending') return b
  return 'pending'
}

export const FIT_LABEL: Record<Fit, string> = { ok: '적합', tight: '빠듯함', no: 'VRAM 부족', unknown: '모름' }

export function fitBadge(f: Fit): BadgeKind {
  return f === 'unknown' ? 'pending' : f
}

/** AI-App node phases shown as plain words (design doc, 상태 매핑). */
export const PHASE_LABEL: Record<string, string> = {
  reviewing: '사전 검토 (생성 가능 여부)',
  terminating: 'VM 종료 대기',
  deleting: 'VM 기록 삭제',
  creating: 'VM 생성 · Running 대기',
  'cleaning-failed': '재고 없음 · 실패한 노드 기록 정리',
  'reading-node': '노드 확인',
  staging: '배포 파일 준비',
  'checking-ssh': 'SSH 접속 확인',
  'install-gpu-driver': 'GPU 드라이버 확인 · 설치',
  'waiting-node-lock': '같은 노드의 다른 배포 대기',
  'install-docker': 'Docker · NVIDIA 툴킷 설치',
  'compose-up': '컨테이너 기동',
  'copy-and-run': '응용 배포 · 포트 응답 확인',
  'opening-ports': '서빙 포트 개방',
  'compose-down': '내리는 중',
  done: '완료',
}

export const CSP_LABEL: Record<string, string> = { aws: 'AWS', azure: 'Azure', gcp: 'GCP' }

export function cspLabel(p: string): string {
  return CSP_LABEL[p.toLowerCase()] ?? p.toUpperCase()
}

/** The fallback specs as short words: the name when only it changes
 * (g6.4xlarge), the region when only it changes (us-west4). The chosen spec,
 * when the list places it, is marked (선택). */
export function fallbackChain(s: { id: string; fallbacks?: string[] }): string {
  const ids = s.fallbacks ?? []
  const parts = [s.id, ...ids].map((id) => id.split('+'))
  const sameName = parts.every((p) => p[2] === parts[0][2])
  const sameRegion = parts.every((p) => p[1] === parts[0][1])
  return ids
    .map((id) => {
      const [, region = '', name = id] = id.split('+')
      const word = sameName ? region : sameRegion ? name : `${name} (${region})`
      return id === s.id ? `${word} (선택)` : word
    })
    .join(' → ')
}

/** Tumblebug createdTime has no zone; the design assumes UTC. */
export function fmtCreated(t?: string): string {
  if (!t) return '—'
  return t.slice(0, 10)
}

const LAYER_LABEL: Record<string, string> = { vm: 'GPU-VM', inference: '추론 서비스', app: 'AI-App', all: '전체' }
const ACTION_LABEL: Record<string, string> = { start: '기동', stop: '중지' }

/** What a task did: 서비스 배포, 서비스 삭제, or a layer start or stop (app-stop, all-start). */
export function taskLabel(kind: string): string {
  if (kind === 'create') return '서비스 배포'
  if (kind === 'delete') return '서비스 삭제'
  const [layer, action] = kind.split('-')
  return LAYER_LABEL[layer] && ACTION_LABEL[action] ? `${LAYER_LABEL[layer]} ${ACTION_LABEL[action]}` : kind
}

/** HH:mm in the viewer's time zone. */
export function fmtClock(ms?: number): string {
  return ms === undefined ? '—' : new Date(ms).toLocaleTimeString('ko-KR', { hour: '2-digit', minute: '2-digit', hour12: false })
}

/** The service a task worked on, by the name the portal shows. */
export function taskService(t: { serviceId: string; serviceName?: string }): string {
  return t.serviceName || (t.serviceId.split('~')[1] ?? t.serviceId)
}

/** Milliseconds of an RFC 3339 time, or of a Tumblebug createdTime, which has no zone and is UTC. */
export function parseTime(t?: string): number | undefined {
  if (!t) return undefined
  const iso = /[zZ]$|[+-]\d\d:?\d\d$/.test(t) ? t : `${t.replace(' ', 'T')}Z`
  const ms = Date.parse(iso)
  return Number.isNaN(ms) ? undefined : ms
}

export function fmtDur(sec: number, withSeconds = true): string {
  const s = Math.max(0, Math.round(sec))
  if (s < 60) return withSeconds ? `${s}초` : '1분 미만'
  const m = Math.floor(s / 60)
  if (m < 60) return withSeconds && s % 60 ? `${m}분 ${s % 60}초` : `${m}분`
  const h = Math.floor(m / 60)
  if (h < 24) return m % 60 ? `${h}시간 ${m % 60}분` : `${h}시간`
  return h % 24 ? `${Math.floor(h / 24)}일 ${h % 24}시간` : `${Math.floor(h / 24)}일`
}
