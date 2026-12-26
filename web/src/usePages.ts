// A list the server sends in pages: the first one, then the next as the end
// comes near, as the core's grids load.
import { useCallback, useEffect, useRef, useState } from 'react'
import { errorText, type Card, type Page } from './api'

const same = (c: Card) => (c.type === 'series' ? `s:${c.series}` : c.type === 'folder' ? `d:${c.ref}` : `m:${c.fid}`)

/** `more` without what `have` holds: a series met again on a later page is not a second tile. */
export function join(have: Card[], more: Card[]): Card[] {
  const seen = new Set(have.map(same))
  return [...have, ...more.filter((c) => !seen.has(same(c)))]
}

export type Pages =
  | { status: 'loading' }
  | { status: 'error'; message: string }
  | { status: 'ready'; items: Card[]; next: string }

/** `fetchPage` of `key`'s list; a new key starts over. */
export function usePages(key: string, fetchPage: (page: string, signal: AbortSignal) => Promise<Page>) {
  const [state, setState] = useState<Pages>({ status: 'loading' })
  const [moreError, setMoreError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [sentinel, setSentinel] = useState<HTMLElement | null>(null)
  const run = useRef<AbortController | null>(null)
  const busy = useRef(false)
  const fetcher = useRef(fetchPage)
  fetcher.current = fetchPage

  useEffect(() => {
    const ac = new AbortController()
    run.current = ac
    busy.current = false
    setMoreError('')
    setState({ status: 'loading' })
    fetcher.current('', ac.signal).then(
      (p) => !ac.signal.aborted && setState({ status: 'ready', items: join([], p.items), next: p.next }),
      (e: unknown) => !ac.signal.aborted && setState({ status: 'error', message: errorText(e) }),
    )
    return () => ac.abort()
  }, [key, attempt])

  const next = state.status === 'ready' ? state.next : ''
  const loadMore = useCallback(() => {
    const ac = run.current
    if (!next || busy.current || !ac) return
    busy.current = true
    setMoreError('')
    fetcher
      .current(next, ac.signal)
      .then(
        (p) => {
          if (ac.signal.aborted) return
          // a cursor that does not move would ask forever
          setState((s) => (s.status === 'ready' ? { status: 'ready', items: join(s.items, p.items), next: p.next === next ? '' : p.next } : s))
        },
        (e: unknown) => !ac.signal.aborted && setMoreError(errorText(e)),
      )
      .finally(() => {
        if (!ac.signal.aborted) busy.current = false
      })
  }, [next])

  useEffect(() => {
    if (!sentinel || !next || moreError) return
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && loadMore(), { rootMargin: '600px' })
    io.observe(sentinel)
    return () => io.disconnect()
  }, [sentinel, next, moreError, loadMore])

  const retry = useCallback(() => setAttempt((n) => n + 1), [])
  return { state, sentinel: setSentinel, loadMore, moreError, retry }
}
