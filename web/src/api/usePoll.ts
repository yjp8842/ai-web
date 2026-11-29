import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { errorText } from './client'

export interface Polled<T> {
  data: T | undefined
  error: string | undefined
  loading: boolean
  refresh: () => void
}

/**
 * Loads `load` now and every `intervalMs` while the component is mounted.
 * A failed refresh keeps the last good data and reports the error.
 */
export function usePoll<T>(load: () => Promise<T>, intervalMs: number, deps: unknown[] = []): Polled<T> {
  const [data, setData] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(true)
  const loadRef = useRef(load)
  useLayoutEffect(() => {
    loadRef.current = load
  })
  const seq = useRef(0)

  const run = useCallback(async () => {
    const mine = ++seq.current
    setLoading(true)
    try {
      const v = await loadRef.current()
      if (mine === seq.current) {
        setData(v)
        setError(undefined)
      }
    } catch (e) {
      if (mine === seq.current) setError(errorText(e))
    } finally {
      if (mine === seq.current) setLoading(false)
    }
  }, [])

  useEffect(() => {
    void run()
    if (intervalMs <= 0) return
    const t = window.setInterval(() => void run(), intervalMs)
    return () => window.clearInterval(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [run, intervalMs, ...deps])

  return { data, error, loading, refresh: () => void run() }
}
