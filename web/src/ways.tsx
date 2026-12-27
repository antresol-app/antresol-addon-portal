// The way «Провайдер» of a film's or series' «Смотреть ▾»: offered when the
// library certainly has the title (the server matches it), and then its title
// sheet. The answer is asked once per profile and title and kept a while.
import { useUser, type ItemDetail } from '@antresol/addon-sdk'
import { useEffect, useSyncExternalStore, type ReactElement } from 'react'
import { getMatch } from './api'
import { StartOffer, type WayOffer } from './offer'
import { TitleSheet } from './TitleSheet'

export const KEEP_MS = 5 * 60_000
export const RETRY_MS = 30_000

interface Answer {
  /** 0: the library has not got it. */
  fid: number
  until: number
}

const answers = new Map<string, Answer>()
const asking = new Set<string>()
const listeners = new Set<() => void>()
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => void listeners.delete(l)
}

function ask(key: string, kind: string, tmdbId: number) {
  const known = answers.get(key)
  if (asking.has(key) || (known && Date.now() < known.until)) return
  asking.add(key)
  getMatch(kind, tmdbId)
    .then(
      (m) => ({ fid: (m.found && m.fid) || 0, until: Date.now() + KEEP_MS }),
      // the last answer stands until it can be asked again
      () => ({ fid: known?.fid ?? 0, until: Date.now() + RETRY_MS }),
    )
    .then((a) => {
      asking.delete(key)
      answers.set(key, a)
      for (const l of listeners) l()
    })
}

export function resetForTests() {
  answers.clear()
  asking.clear()
  last.clear()
}

// the title each answer was last offered for, for the way's run
const last = new Map<string, number>()
const titleKey = (kind: string, tmdbId: number) => `${kind}:${tmdbId}`

/** The way's `useAvailable`: null while asking, then whether the library has the title. */
export function useAvailable(t: { kind: string; tmdbId: number }): boolean | null {
  const user = useUser()?.id ?? 0
  const known = t.tmdbId > 0 && (t.kind === 'movie' || t.kind === 'series')
  const key = `${user}:${titleKey(t.kind, t.tmdbId)}`
  const answer = useSyncExternalStore(subscribe, () => answers.get(key))
  useEffect(() => {
    if (known) ask(key, t.kind, t.tmdbId)
  }, [known, key, t.kind, t.tmdbId])
  if (!known) return false
  if (!answer) return null
  if (answer.fid) last.set(titleKey(t.kind, t.tmdbId), answer.fid)
  return answer.fid > 0
}

/** The way's `run`: an offer is started as it is; else the title's sheet, which the app draws until it closes. */
export function runWay(item: ItemDetail, close: () => void, offer?: WayOffer): ReactElement | undefined {
  if (offer) return <StartOffer offer={offer} onDone={close} />
  const fid = last.get(titleKey(item.kind, item.tmdbId ?? 0))
  if (!fid) return undefined
  return <TitleSheet fid={fid} onClose={close} onPlay={close} />
}
