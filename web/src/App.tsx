import { useCallback, useEffect, useState } from 'react'
import { Navigate, Route, Routes, useLocation } from 'react-router-dom'
import Splash from './components/Splash'
import DashboardPage from './pages/DashboardPage'
import DeployPage from './pages/DeployPage'
import ServicePage from './pages/ServicePage'

/** 화면 전환 시 스크롤을 맨 위로 되돌린다 (SPA 기본 동작은 스크롤 유지). */
function ScrollToTop() {
  const { pathname } = useLocation()
  useEffect(() => {
    window.scrollTo({ top: 0 })
  }, [pathname])
  return null
}

export default function App() {
  const { pathname } = useLocation()
  // 포털 첫 주소(/)로 들어왔을 때만 로딩 상자를 대시보드 위에 한 번 띄운다
  const [splash, setSplash] = useState(() => pathname === '/')
  const closeSplash = useCallback(() => setSplash(false), [])

  return (
    <>
      <ScrollToTop />
      <Routes>
        <Route path="/" element={<Navigate to="/dashboard" replace />} />
        <Route path="/dashboard" element={<DashboardPage />} />
        <Route path="/deploy" element={<DeployPage />} />
        <Route path="/services" element={<ServicePage />} />
        <Route path="/services/:id" element={<ServicePage />} />
        <Route path="*" element={<Navigate to="/dashboard" replace />} />
      </Routes>
      {splash && <Splash onDone={closeSplash} />}
    </>
  )
}
