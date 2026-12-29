// «Медиатека»: the provider's sections, a search, filters and a poster grid
// that loads more as it is scrolled. What is chosen lives in the address, so
// Back returns to it; a title opens in a sheet over the grid.
import { Icon, ui, useDebounced, useUser } from '@antresol/addon-sdk'
import { useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { errorText, getCatalog, getList, search, type Card, type Catalog } from '../api'
import { useT } from '../i18n'
import styles from '../Library.module.css'
import { settingsPath } from '../paths'
import { Tile } from '../Tile'
import { TitleSheet } from '../TitleSheet'
import { usePages } from '../usePages'

const { Button, Chips, EmptyState, Select, Skeleton, TextField } = ui

export function Library() {
  const t = useT()
  const navigate = useNavigate()
  const user = useUser()
  const [catalog, setCatalog] = useState<Catalog | null>(null)
  const [error, setError] = useState('')
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const ac = new AbortController()
    setError('')
    getCatalog(ac.signal).then(setCatalog, (e: unknown) => !ac.signal.aborted && setError(errorText(e)))
    return () => ac.abort()
  }, [attempt])

  let body
  if (error) {
    body = (
      <EmptyState
        icon={<Icon name="warning" size={48} strokeWidth={1.4} />}
        title={error}
        role="alert"
        actions={
          <Button variant="secondary" onClick={() => setAttempt((n) => n + 1)}>
            {t('common.retry')}
          </Button>
        }
      />
    )
  } else if (!catalog) {
    body = <GridSkeleton />
  } else if (!catalog.configured) {
    body = (
      <EmptyState
        icon={<Icon name="film" size={48} strokeWidth={1.4} />}
        title={t('library.notSet')}
        actions={
          user?.isAdmin && (
            <Button variant="secondary" onClick={() => navigate(settingsPath)}>
              {t('library.setUp')}
            </Button>
          )
        }
      />
    )
  } else {
    return <Browse catalog={catalog} />
  }
  return (
    <div>
      <header className={styles.header}>
        <h1 className={styles.title}>{t('library.title')}</h1>
      </header>
      {body}
    </div>
  )
}

function GridSkeleton() {
  const t = useT()
  return (
    <ul className={styles.grid} aria-busy="true" aria-label={t('common.loading')}>
      {Array.from({ length: 16 }, (_, i) => (
        <li key={i} className={styles.cell}>
          <Skeleton className={styles.skeleton} />
        </li>
      ))}
    </ul>
  )
}

function Browse({ catalog }: { catalog: Catalog }) {
  const t = useT()
  const navigate = useNavigate()
  const location = useLocation()
  const [params, setParams] = useSearchParams()
  const query = params.get('q') ?? ''
  const [typed, setTyped] = useState(query)
  const wanted = useDebounced(typed.trim(), 600)
  const cat = Number(params.get('cat')) || catalog.categories[0]?.id || 0
  const folder = params.get('dir') ?? ''
  const filters = params.getAll('f')
  const sheet = Number(params.get('t')) || 0

  const change = (apply: (p: URLSearchParams) => void) => {
    const next = new URLSearchParams(params)
    apply(next)
    setParams(next, { replace: true })
  }

  // what is typed becomes the address once it rests
  const settled = useRef(query) // the search both the field and the address had last
  useEffect(() => {
    if (wanted === query) return
    settled.current = wanted
    change((p) => (wanted ? p.set('q', wanted) : p.delete('q')))
    // only a new text moves the address
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted])

  // the address moved without the field (a folder opened, Back): the field follows
  useEffect(() => {
    if (query === settled.current) return
    settled.current = query
    setTyped(query)
  }, [query])

  // the provider's filters run over its whole library: with one chosen no
  // section is, and choosing a section drops them
  const at = filters.length ? {} : folder ? { ref: folder } : { cat }
  const key = query ? `q:${query}` : filters.length ? `f:${filters.join()}` : `${folder || cat}`
  const pages = usePages(key, (page, signal) => (query ? search(query, page, signal) : getList(at, filters, page, signal)))

  const to = (card: Card) => {
    const next = new URLSearchParams(params)
    if (card.type === 'folder') {
      next.set('dir', card.ref ?? '')
      next.delete('q')
    } else next.set('t', String(card.fid))
    return { search: `?${next}` }
  }

  // Back closes a sheet the grid opened; one from a link is just dropped
  const close = () => {
    if ((location.state as { opened?: boolean } | null)?.opened) navigate(-1)
    else change((p) => p.delete('t'))
  }

  const pick = (group: number, id: string) =>
    change((p) => {
      const kept = p.getAll('f').filter((f) => !f.startsWith(`${group}.`))
      p.delete('f')
      for (const f of id ? [...kept, id] : kept) p.append('f', f)
      p.delete('dir')
    })

  const { state } = pages
  return (
    <div>
      <header className={styles.header}>
        <h1 className={styles.title}>{t('library.title')}</h1>
        <TextField
          className={styles.search}
          type="search"
          size="small"
          label={t('library.search')}
          hideLabel
          placeholder={t('library.search')}
          value={typed}
          onChange={(e) => setTyped(e.target.value)}
          onClear={() => setTyped('')}
          clearLabel={t('library.clear')}
        />
      </header>

      {!query && (
        <div className={styles.tools}>
          <Chips
            label={t('library.sections')}
            chips={catalog.categories.map((c) => ({ value: String(c.id), label: c.title }))}
            value={folder || filters.length ? '' : String(cat)}
            onChange={(v) =>
              change((p) => {
                p.set('cat', v)
                p.delete('dir')
                p.delete('f')
              })
            }
          />
          {catalog.filters.length > 0 && (
            <div className={styles.filters}>
              {catalog.filters.map((f, group) => (
                <Select
                  key={group}
                  label={f.title}
                  showLabel
                  value={filters.find((x) => x.startsWith(`${group}.`)) ?? ''}
                  options={[{ value: '', label: t('library.all') }, ...f.options.map((o) => ({ value: o.id, label: o.title }))]}
                  onChange={(id) => pick(group, id)}
                />
              ))}
            </div>
          )}
        </div>
      )}

      {state.status === 'loading' && <GridSkeleton />}
      {state.status === 'error' && (
        <EmptyState
          icon={<Icon name="warning" size={48} strokeWidth={1.4} />}
          title={state.message}
          role="alert"
          actions={
            <Button variant="secondary" onClick={pages.retry}>
              {t('common.retry')}
            </Button>
          }
        />
      )}
      {state.status === 'ready' && state.items.length === 0 && !state.next && (
        <EmptyState icon={<Icon name="search" size={48} strokeWidth={1.4} />} title={t('library.empty')} />
      )}
      {state.status === 'ready' && (
        <>
          <ul className={styles.grid} aria-label={t('library.title')}>
            {state.items.map((c) => (
              <li key={c.type === 'series' ? `s:${c.series}` : (c.fid ?? c.ref)} className={styles.cell}>
                <Tile card={c} to={to(c)} />
              </li>
            ))}
          </ul>
          {pages.moreError ? (
            <div className={styles.more} role="alert">
              <span>{pages.moreError}</span>
              <Button variant="secondary" size="small" onClick={pages.loadMore}>
                {t('common.retry')}
              </Button>
            </div>
          ) : (
            <div ref={pages.sentinel} className={styles.sentinel} aria-hidden />
          )}
        </>
      )}

      {sheet > 0 && <TitleSheet key={sheet} fid={sheet} onClose={close} />}
    </div>
  )
}
