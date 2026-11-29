import { useEffect, useState } from 'react'
import type { Model, Service } from '../api/types'

/**
 * Temporary overlay for checking where screen data comes from (mock mode).
 * real: a response saved from the integration VM (2026-11-26), shown as is.
 * calc: computed by the BFF or the screen from real responses.
 * fake: mock simulation, seed data written for the mock, or a fixed UI value.
 */
export type SourceKind = 'real' | 'calc' | 'fake'

const LABEL: Record<SourceKind, string> = { real: '실조회', calc: '계산', fake: '가짜' }

/** Props to spread on an element to mark its data source. */
export function src(kind: SourceKind, note?: string) {
  return { 'data-src': kind, 'data-src-label': note ? `${LABEL[kind]} · ${note}` : LABEL[kind] }
}

/** A service the mock executor created (not on the integration VM). */
export function isFakeService(s: Pick<Service, 'managedBy'>): boolean {
  return s.managedBy === 'ai-mcmp-portal'
}

/** The three seed models were written from the ai-app docs for the mock. */
export function isFakeModel(m: Model): boolean {
  return m.origin === 'seed'
}

const STORAGE_KEY = 'aimcmp.showSource'

function readFlag(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) !== 'off'
  } catch {
    return true
  }
}

/** Floating legend with an on/off switch; the overlay is CSS on body.show-src. */
export function SourceLegend() {
  const [on, setOn] = useState(readFlag)
  useEffect(() => {
    document.body.classList.toggle('show-src', on)
    try {
      localStorage.setItem(STORAGE_KEY, on ? 'on' : 'off')
    } catch {
      // storage unavailable: the switch still works for this page view
    }
  }, [on])
  return (
    <div className="src-legend" role="region" aria-label="데이터 출처 표시">
      <label className="src-toggle">
        <input type="checkbox" checked={on} onChange={(e) => setOn(e.target.checked)} />
        데이터 출처 표시
      </label>
      {on && (
        <ul>
          <li>
            <span className="src-sw src-sw-real" /> 실조회: 2026-11-26 통합 VM 응답 그대로
          </li>
          <li>
            <span className="src-sw src-sw-calc" /> 계산: 실조회 값을 합산 · 판정
          </li>
          <li>
            <span className="src-sw src-sw-fake" /> 가짜: 시뮬레이션 · 목용 시드 · 화면 고정값
          </li>
        </ul>
      )}
    </div>
  )
}
