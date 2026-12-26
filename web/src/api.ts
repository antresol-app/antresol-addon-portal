// The addon's own server API, through the app's proxy
// (/api/addons/portal/x/…). A failed call throws ApiError with the server's
// words as its message.
import { addonApi, ApiError, locale, type PlayRequest, type PlayResponse } from '@antresol/addon-sdk'

export const ID = 'portal'
const api = addonApi(ID)

export interface Choice {
  id: string
  title: string
}

export interface Catalog {
  configured: boolean
  categories: { id: number; title: string }[]
  filters: { title: string; options: Choice[] }[]
}

export interface Card {
  fid?: number
  type: 'movie' | 'series' | 'folder'
  title: string
  year?: number
  poster?: string
  badges?: string[]
  /** A series: the seasons this page holds, and what they share. */
  seasons?: number
  series?: string
  /** A folder's reference. */
  ref?: string
}

export interface Page {
  items: Card[]
  /** The cursor of the next page ('' on the last one). */
  next: string
}

export interface Episode {
  fid: number
  number: number
  positionMs?: number
  durationMs?: number
  watched?: boolean
}

export interface Season {
  fid: number
  number: number
  year?: number
}

export interface Resume {
  fid: number
  episode: number
  season: number
  number: number
  positionMs: number
}

export interface Title {
  type: 'movie' | 'series'
  fid: number
  title: string
  year?: number
  duration?: number
  age?: number
  imdb?: number
  description?: string
  poster?: string
  badges?: string[]
  position?: { positionMs: number; durationMs: number }
  seasons?: Season[]
  episodes?: Episode[]
  resume?: Resume
}

export interface LinkState {
  /** The link, masked. */
  link: string
  state: 'unset' | 'ok' | 'refused' | 'down' | 'error'
  categories: number
}

export interface PlayBody {
  fid: number
  episode: number
  quality: string
  startSec: number
  caps: PlayRequest['caps']
  audioIndex?: number
  replaceSession?: string
  refresh?: boolean
}

const qs = (params: [string, string | number][]): string => {
  const p = new URLSearchParams()
  for (const [k, v] of params) if (v !== '') p.append(k, String(v))
  const s = p.toString()
  return s ? `?${s}` : ''
}

export const getCatalog = (signal?: AbortSignal) => api.get<Catalog>('catalog', signal)

/** A page of a section (`cat`), of a folder (`ref`) or of what `filters` leave of the whole library. */
export const getList = (at: { cat?: number; ref?: string }, filters: string[], page: string, signal?: AbortSignal) =>
  api.get<Page>(`list${qs([['cat', at.cat ?? ''], ['ref', at.ref ?? ''], ...filters.map((f): [string, string] => ['f', f]), ['page', page]])}`, signal)

export const search = (q: string, page: string, signal?: AbortSignal) => api.get<Page>(`search${qs([['q', q], ['page', page]])}`, signal)

/** A film or a season; `follow`: the season the profile goes on in. */
export const getTitle = (fid: number, follow: boolean, signal?: AbortSignal) =>
  api.get<Title>(`title${qs([['fid', fid], ['follow', follow ? 1 : '']])}`, signal)

export const getMatch = (kind: string, tmdbId: number) => api.get<{ found: boolean; fid?: number }>(`match${qs([['kind', kind], ['tmdbId', tmdbId]])}`)

export const play = (body: PlayBody) => api.post<PlayResponse>('play', body)

/**
 * A call that has to outlive the page (the last position, the stream's stop).
 * The SDK's `addonApi` has no `keepalive`, so it goes to the same path under
 * the proxy, with what the app's own calls send.
 */
async function leaving(method: 'PUT' | 'DELETE', path: string, body: unknown): Promise<void> {
  const res = await fetch(`/api/addons/${ID}/x/${path}`, {
    method,
    credentials: 'same-origin',
    keepalive: true,
    headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'Accept-Language': locale().slice(0, 2) },
    body: JSON.stringify(body),
  })
  if (!res.ok) throw new ApiError(res.status, res.statusText)
}

export const stopPlay = (session: string, keepalive = false): Promise<void> => {
  const path = `media/${encodeURIComponent(session)}`
  return keepalive ? leaving('DELETE', path, {}) : api.del<void>(path)
}

export const saveProgress = (body: { fid: number; episode: number; positionMs: number; durationMs: number }, keepalive = false): Promise<void> =>
  keepalive ? leaving('PUT', 'progress', body) : api.put<void>('progress', body)

export const getLinkState = (signal?: AbortSignal) => api.get<LinkState>('admin/settings', signal)
export const saveLink = (link: string) => api.put<LinkState>('admin/settings', { link })
export const removeLink = () => api.del<LinkState>('admin/settings')
export const checkLink = () => api.post<LinkState>('admin/check')

export const errorText = (e: unknown) => (e instanceof Error ? e.message : String(e))
export const forbidden = (e: unknown) => e instanceof ApiError && e.status === 403
