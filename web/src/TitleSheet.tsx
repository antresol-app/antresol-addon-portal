// A film or a series of the library in a sheet: the poster, what is known of
// it, and «Смотреть»; a series with its seasons and episodes. It opens where
// the profile stopped.
import { Icon, locale, ui } from '@antresol/addon-sdk'
import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router'
import { errorText, getTitle, type Title } from './api'
import { at, length } from './format'
import { useT } from './i18n'
import { playPath, type PlayState } from './paths'
import styles from './TitleSheet.module.css'

const { Artwork, Badges, Chips, ClampedText, GroupedSection, InlineError, ListSelectRow, Sheet, Spinner, Button } = ui

export interface TitleSheetProps {
  fid: number
  onClose: () => void
  /** Before the player opens (a way's sheet closes first). */
  onPlay?: () => void
}

export function TitleSheet({ fid, onClose, onPlay }: TitleSheetProps) {
  const t = useT()
  const navigate = useNavigate()
  // the season asked for; the first answer may go on in another one
  const [asked, setAsked] = useState({ fid, follow: true })
  const [data, setData] = useState<Title | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const ac = new AbortController()
    setError('')
    getTitle(asked.fid, asked.follow, ac.signal).then(setData, (e: unknown) => !ac.signal.aborted && setError(errorText(e)))
    return () => ac.abort()
  }, [asked, attempt])

  const go = (season: number, episode: number, startSec?: number) => {
    onPlay?.()
    navigate(playPath(season, episode), { state: { startSec } satisfies PlayState })
  }

  const actions = []
  if (data?.type === 'movie') {
    const stopped = data.position?.positionMs ?? 0
    if (stopped > 0) actions.push({ label: t('title.restart'), run: () => go(data.fid, 0, 0) })
    actions.push({
      label: stopped > 0 ? t('title.resume', { time: at(stopped) }) : t('title.watch'),
      kind: 'primary' as const,
      run: () => go(data.fid, 0, stopped / 1000),
    })
  } else if (data?.type === 'series') {
    const r = data.resume
    const first = data.episodes?.[0]
    if (r) {
      actions.push({
        label: t('title.resumeEpisode', { season: r.season, episode: r.number }),
        kind: 'primary' as const,
        run: () => go(r.fid, r.episode, r.positionMs / 1000),
      })
    } else if (first) {
      actions.push({ label: t('title.watch'), kind: 'primary' as const, run: () => go(data.fid, first.fid) })
    }
  }

  const facts = data ? [data.year, length(t, data.duration ?? 0), data.age ? `${data.age}+` : ''].filter(Boolean).join(' · ') : ''
  // as the core writes a rating: «IMDb 7,4»
  const rating = data?.imdb ? t('title.imdb', { v: data.imdb.toLocaleString(locale(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }) }) : ''
  const seasons = data?.seasons ?? []
  const twice = (n: number) => seasons.filter((s) => s.number === n).length > 1
  const loadingSeason = data !== null && !asked.follow && data.fid !== asked.fid

  return (
    <Sheet title={data?.title ?? ''} role="dialog" size="large" dismissOnOutside onCancel={onClose} actions={actions}>
      {error ? (
        <div className={styles.problem}>
          <InlineError>{error}</InlineError>
          <Button size="small" variant="secondary" onClick={() => setAttempt((n) => n + 1)}>
            {t('common.retry')}
          </Button>
        </div>
      ) : !data ? (
        <div className={styles.loading}>
          <Spinner size="lg" label={t('common.loading')} />
        </div>
      ) : (
        <div className={styles.body}>
          <div className={styles.head}>
            <span className={styles.poster}>
              <Artwork src={data.poster} width={160} eager className={styles.image} fallback={<Icon name="film" size={32} />} />
            </span>
            <div className={styles.facts}>
              {facts && <span className={styles.line}>{facts}</span>}
              {rating && <span className={styles.line}>{rating}</span>}
              <Badges items={data.badges} />
            </div>
          </div>
          {data.description &&
            (data.type === 'movie' ? (
              <p className={styles.text}>{data.description}</p>
            ) : (
              <ClampedText text={data.description} title={data.title} lines={2} className={styles.text} />
            ))}
          {data.type === 'series' && seasons.length > 1 && (
            <Chips
              label={t('title.seasons')}
              chips={seasons.map((s) => ({
                value: String(s.fid),
                label: twice(s.number) && s.year ? t('title.seasonYear', { n: s.number, year: s.year }) : t('title.season', { n: s.number }),
              }))}
              value={String(asked.follow ? data.fid : asked.fid)}
              onChange={(v) => setAsked({ fid: Number(v), follow: false })}
            />
          )}
          {data.type === 'series' && (
            <div aria-busy={loadingSeason || undefined}>
              <GroupedSection>
                {(data.episodes ?? []).map((e) => (
                  <ListSelectRow
                    key={e.fid}
                    label={t('title.episode', { n: e.number })}
                    hint={e.watched ? t('title.watched') : e.positionMs ? at(e.positionMs) : undefined}
                    disabled={loadingSeason}
                    onSelect={() => go(data.fid, e.fid, e.watched ? 0 : (e.positionMs ?? 0) / 1000)}
                  />
                ))}
              </GroupedSection>
            </div>
          )}
        </div>
      )}
    </Sheet>
  )
}
