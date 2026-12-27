// /addons/portal/play/:fid[/:episode] — a film or an episode in the core's
// player (ui.Player): the stream through the addon's proxy, the quality and
// sound track menus, the place saved as it plays and the next episode.
import { ui, yieldSession, type MediaFile, type PlayRequest, type StreamPlayback, type UpNext } from '@antresol/addon-sdk'
import { Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router'
import { errorText, getTitle, play, saveProgress, stopPlay, type Title } from '../api'
import { useT } from '../i18n'
import { capped, takeOpened } from '../offer'
import { libraryPath, playPath, type PlayState } from '../paths'
import { keepQuality, savedQuality } from '../quality'
import styles from './Player.module.css'

const { Button, InlineError, Player: CorePlayer, Spinner } = ui

export function Player() {
  // video and music never play over each other (ui.Player does not do it)
  useLayoutEffect(() => yieldSession(), [])
  const { fid = '', episode = '' } = useParams()
  const location = useLocation()
  // every navigation is a new session (the next episode, another film)
  return <Session key={location.key} fid={Number(fid) || 0} episode={Number(episode) || 0} given={(location.state as PlayState | null)?.startSec} />
}

function Session({ fid, episode, given }: { fid: number; episode: number; given?: number }) {
  const t = useT()
  const navigate = useNavigate()
  const location = useLocation()
  const [data, setData] = useState<Title | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)
  // the height an offer asked for: it holds while the player chooses («Авто»)
  const cap = (location.state as PlayState | null)?.maxHeight
  const quality = useRef(cap ? '' : savedQuality())

  useEffect(() => {
    const ac = new AbortController()
    setError('')
    getTitle(fid, false, ac.signal).then(setData, (e: unknown) => !ac.signal.aborted && setError(errorText(e)))
    return () => ac.abort()
  }, [fid, attempt])

  const close = useCallback(() => {
    if (location.key !== 'default' && window.history.length > 1) navigate(-1)
    else navigate(`${libraryPath}?t=${fid}`, { replace: true })
  }, [location.key, navigate, fid])

  const stream = useMemo<StreamPlayback>(
    () => ({
      stop: (session, keepalive) => stopPlay(session, keepalive),
      initialQuality: quality.current,
      saveProgress: (positionMs, durationMs, keepalive) =>
        saveProgress({ fid, episode, positionMs: Math.round(positionMs), durationMs: Math.round(durationMs) }, keepalive),
      // there is one source: back to the title
      onOtherSource: close,
      onQuality: (q) => {
        quality.current = q
        keepQuality(q)
      },
    }),
    [fid, episode, close],
  )

  const start = useCallback(
    (_f: MediaFile, body: PlayRequest) => {
      const asked = typeof body.quality === 'string' ? body.quality : quality.current
      // the first play of an offer: its stream is already open
      const ready = body.replaceSession || body.refresh ? null : takeOpened(fid, episode, asked)
      if (ready) return Promise.resolve(ready)
      return play({
        fid,
        episode,
        quality: asked,
        startSec: body.startSec ?? 0,
        caps: capped(body.caps, cap),
        audioIndex: body.audioIndex,
        replaceSession: body.replaceSession,
        refresh: body.refresh,
      })
    },
    [fid, episode, cap],
  )

  const current = data?.episodes?.findIndex((e) => e.fid === episode) ?? -1
  const now = data?.episodes?.[current]
  const following = current >= 0 ? data?.episodes?.[current + 1] : undefined
  const season = data?.seasons?.find((s) => s.fid === fid)?.number ?? 1
  const title = data?.title ?? ''
  const parts = useMemo<MediaFile[]>(() => [{ id: 0, name: title, size: 0, audio: [], subs: [] }], [title])

  if (!data) {
    return (
      <div className={styles.wait}>
        {error ? (
          <>
            <InlineError>{error}</InlineError>
            <Button variant="secondary" size="small" onClick={() => setAttempt((n) => n + 1)}>
              {t('common.retry')}
            </Button>
            <Button variant="link" onClick={close}>
              {t('common.cancel')}
            </Button>
          </>
        ) : (
          <Spinner size="lg" label={t('common.loading')} />
        )}
      </div>
    )
  }
  const saved = now ? (now.watched ? 0 : (now.positionMs ?? 0)) : (data.position?.positionMs ?? 0)
  const next: UpNext | undefined = following
    ? {
        code: t('player.code', { season, episode: following.number }),
        title: t('title.episode', { n: following.number }),
        image: data.poster,
        play: () => navigate(playPath(fid, following.fid), { replace: true, state: { startSec: 0 } satisfies PlayState }),
      }
    : undefined
  return (
    <Suspense fallback={<div className={styles.wait} />}>
      <CorePlayer
        itemId={0}
        title={title}
        subtitle={now ? t('player.episode', { season, episode: now.number }) : undefined}
        artwork={data.poster}
        parts={parts}
        startSec={given ?? saved / 1000}
        next={next}
        onClose={close}
        start={start}
        stream={stream}
      />
    </Suspense>
  )
}
