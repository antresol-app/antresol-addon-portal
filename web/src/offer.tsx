// An offer of the hook ways.offers started from the app's title page (a watch
// way with `offerWay`): the stream is opened here, so that one which does not
// start is told to the app while its page is still there, and the player then
// takes that opened stream.
import type { PlayRequest, PlayResponse } from '@antresol/addon-sdk'
import { useEffect } from 'react'
import { useNavigate } from 'react-router'
import { getTitle, play, stopPlay } from './api'
import { playPath, type PlayState } from './paths'
import { savedQuality } from './quality'

/** What the app hands a watch way to start (ItemAction.offerWay, core 0.8.107; an older app hands nothing). */
export interface WayOffer {
  way: string
  ref: string
  voice?: string
  season?: number
  episode?: number
  caps: PlayRequest['caps']
  fail: (error?: unknown) => void
}

/** A ref of an offer: «f:<film>» or «e:<season>:<episode>», then «@<height>» (internal/api/app.go). */
export function parseRef(ref: string): { fid: number; episode: number; height: number } | null {
  const m = /^(?:f:(\d+)|e:(\d+):(\d+))(?:@(\d+))?$/.exec(ref)
  if (!m) return null
  return { fid: Number(m[1] ?? m[2]), episode: Number(m[3] ?? 0), height: Number(m[4] ?? 0) }
}

/** The player's caps with nothing above `height` (0: any). */
export const capped = (caps: PlayRequest['caps'], height: number | undefined): PlayRequest['caps'] =>
  height ? { ...caps, maxHeight: Math.min(caps.maxHeight || height, height) } : caps

interface Opened {
  fid: number
  episode: number
  quality: string
  answer: PlayResponse
}

let opened: Opened | null = null

/**
 * The stream opened for this film or episode, once; one of another quality is
 * closed, and the player asks for its own.
 */
export function takeOpened(fid: number, episode: number, quality: string): PlayResponse | null {
  const o = opened
  if (!o || o.fid !== fid || o.episode !== episode) return null
  opened = null
  if (o.quality === quality) return o.answer
  close(o.answer)
  return null
}

const close = (a: PlayResponse) => {
  if (a.session) stopPlay(a.session).catch(() => {})
}

async function open(offer: WayOffer): Promise<Opened & { state: PlayState }> {
  const ref = parseRef(offer.ref)
  if (!ref) throw new Error('not a ref of an offer')
  const { fid, episode, height } = ref
  const title = await getTitle(fid, false)
  const now = episode ? title.episodes?.find((e) => e.fid === episode) : undefined
  const startSec = (episode ? (now?.watched ? 0 : (now?.positionMs ?? 0)) : (title.position?.positionMs ?? 0)) / 1000
  // a row of a lower picture: its height decides, not the quality kept from before
  const quality = height ? '' : savedQuality()
  const answer = await play({ fid, episode, quality, startSec, caps: capped(offer.caps, height) })
  return { fid, episode, quality, answer, state: { startSec, ...(height ? { maxHeight: height } : {}) } }
}

/** Drawn by the app until the offer has started (`onDone`) or could not (`offer.fail`). */
export function StartOffer({ offer, onDone }: { offer: WayOffer; onDone: () => void }) {
  const navigate = useNavigate()
  useEffect(() => {
    let left = false
    open(offer).then(
      ({ state, ...stream }) => {
        if (left) return close(stream.answer)
        opened = stream
        navigate(playPath(stream.fid, stream.episode), { state })
        onDone()
      },
      (e: unknown) => {
        if (!left) offer.fail(e)
      },
    )
    return () => {
      left = true
    }
    // one offer, started once: the app draws a new element for another
  }, [])
  return null
}
