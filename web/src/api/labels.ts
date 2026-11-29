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

/** Tumblebug createdTime has no zone; the design assumes UTC. */
export function fmtCreated(t?: string): string {
  if (!t) return '—'
  return t.slice(0, 10)
}
