import { useEffect, useState } from 'react'

const STEP_MS = 60
const STEP = 2
/** 100%를 잠깐 보여 준 뒤 닫는다 */
const HOLD_MS = 300
const FADE_MS = 250

interface Props {
  onDone: () => void
}

/** 포털을 처음 열 때 대시보드 위에 잠깐 떠 있는 로딩 상자 */
export default function Splash({ onDone }: Props) {
  const [pct, setPct] = useState(0)
  const [leaving, setLeaving] = useState(false)

  useEffect(() => {
    if (leaving) {
      const t = window.setTimeout(onDone, FADE_MS)
      return () => window.clearTimeout(t)
    }
    if (pct >= 100) {
      const t = window.setTimeout(() => setLeaving(true), HOLD_MS)
      return () => window.clearTimeout(t)
    }
    const t = window.setTimeout(() => setPct((p) => Math.min(100, p + STEP)), STEP_MS)
    return () => window.clearTimeout(t)
  }, [pct, leaving, onDone])

  // 상자가 떠 있는 동안 뒤 화면은 스크롤되지 않게
  useEffect(() => {
    const prev = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    return () => {
      document.body.style.overflow = prev
    }
  }, [])

  return (
    <div className={leaving ? 'intro is-leaving' : 'intro'}>
      <section className="intro-box" role="dialog" aria-modal="true" aria-labelledby="intro-title">
        <div className="intro-mark" aria-hidden="true">
          <span className="intro-halo" />
          <div className="intro-orbit">
            <svg viewBox="0 0 200 200">
              <circle cx="100" cy="100" r="99" />
            </svg>
            <span className="intro-dot intro-dot-a" />
            <span className="intro-dot intro-dot-b" />
            <span className="intro-dot intro-dot-c" />
          </div>
          <span className="intro-tile">
            <img src="/logo.png" alt="" />
          </span>
        </div>
        <h1 id="intro-title" className="intro-title">
          AI-MCMP
        </h1>
        <p className="intro-tagline">하나의 클라우드를 넘어, 하나의 AI 컴퓨팅 인프라로</p>
        <p className="intro-desc">
          서로 다른 컴퓨팅 환경의 아키텍처를 유연하게 융합함으로써{' '}
          <br />
          하부 시스템의 난제는 플랫폼이 온전히 감당하여 세상에 막힘없는 AI 서비스를 제공합니다.
        </p>
        <div
          className="intro-progress"
          role="progressbar"
          aria-label="포털 불러오는 중"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
        >
          <div className="intro-progress-f" style={{ width: `${pct}%` }} />
        </div>
      </section>
    </div>
  )
}
