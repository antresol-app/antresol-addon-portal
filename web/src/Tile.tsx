// A poster of the library's grid, as the core's own tiles look.
import { Icon, ui } from '@antresol/addon-sdk'
import { Link, type To } from 'react-router'
import type { Card } from './api'
import { useT } from './i18n'
import styles from './Library.module.css'

const { Artwork } = ui

export function Tile({ card, to }: { card: Card; to: To }) {
  const t = useT()
  const about = [card.seasons && card.seasons > 1 ? t('title.seasonCount', { n: card.seasons }) : card.year, ...(card.badges ?? [])]
    .filter(Boolean)
    .join(' · ')
  return (
    <Link className={styles.tile} to={to} state={{ opened: true }}>
      <span className={styles.media}>
        <Artwork
          src={card.poster}
          width={240}
          sizes="(max-width: 699px) 33vw, 14vw"
          className={styles.image}
          fallback={<Icon name={card.type === 'folder' ? 'folder' : 'film'} size={32} />}
        />
      </span>
      <span className={styles.name}>{card.title}</span>
      {about && <span className={styles.about}>{about}</span>}
    </Link>
  )
}
