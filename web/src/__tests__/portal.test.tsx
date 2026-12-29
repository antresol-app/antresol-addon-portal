// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation, useNavigate } from 'react-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import '../index'
import { Library } from '../pages/Library'
import { Player } from '../pages/Player'
import { Settings } from '../pages/Settings'
import { parseRef, type WayOffer } from '../offer'
import { player, registered, serve, signIn } from '../test/sdk'
import { resetForTests, runWay, useAvailable } from '../ways'
import { join } from '../usePages'

// jsdom has none: the sentinel's observer, driven by the test
let observed: (() => void)[] = []
class Observer {
  constructor(private cb: IntersectionObserverCallback) {}
  observe(target: Element) {
    observed.push(() => this.cb([{ isIntersecting: true, target } as IntersectionObserverEntry], this as unknown as IntersectionObserver))
  }
  disconnect() {}
}

beforeEach(() => {
  observed = []
  vi.stubGlobal('IntersectionObserver', Observer)
  resetForTests()
  signIn()
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  player.props = null
})

let where = ''
let state: any
function Probe() {
  const l = useLocation()
  where = l.pathname + l.search
  state = l.state
  return null
}
const page = (element: React.ReactElement, at: string, path = '*') =>
  render(
    <MemoryRouter initialEntries={[at]}>
      <Routes>
        <Route path={path} element={element} />
        {path !== '*' && <Route path="*" element={null} />}
      </Routes>
      <Probe />
    </MemoryRouter>,
  )

const catalog = {
  configured: true,
  categories: [
    { id: 1, title: 'Фильмы' },
    { id: 2, title: 'Сериалы' },
  ],
  filters: [{ title: 'Год', options: [{ id: '0.1', title: '1999' }] }],
}
const film = (fid: number, title: string) => ({ fid, type: 'movie', title, year: 1999 })

describe('registration', () => {
  const entry = () => registered.get('portal')
  it('is for adults without an age limit', () => {
    const visible = entry().profileMenu[0].visible
    expect(visible({ isKid: false, isAdmin: false })).toBe(true)
    expect(visible({ isKid: false, isAdmin: false, maxRating: '16+' })).toBe(false)
    expect(visible({ isKid: true, isAdmin: false })).toBe(false)
    expect(visible({ isKid: false, isAdmin: true, maxRating: '16+' })).toBe(true)
  })
  it('has both languages for every key', () => {
    const { ru, en } = entry().strings
    expect(Object.keys(en).sort()).toEqual(Object.keys(ru).sort())
    for (const k of [entry().itemActions[0].label, entry().profileMenu[0].label, entry().manageTiles[0].label]) expect(ru[k]).toBeTruthy()
    for (const r of entry().routes) expect(ru[r.title]).toBeTruthy()
  })
  it('keeps settings to admins', () => {
    expect(entry().routes.find((r: any) => r.path === 'settings').admin).toBe(true)
  })
})

describe('pages', () => {
  it('a series met again on a later page is one tile', () => {
    const a = { type: 'series' as const, series: 'x', title: 'X', fid: 1 }
    expect(join([a], [{ ...a, fid: 2 }, { type: 'movie', title: 'M', fid: 3 }]).map((c) => c.fid)).toEqual([1, 3])
  })

  it('shows the first section and loads the next page at the end', async () => {
    const api = serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [film(1, 'Первый')], next: '12' },
      'GET list?cat=1&page=12': { items: [film(2, 'Второй')], next: '' },
    })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Первый')
    await act(async () => observed.at(-1)!())
    await screen.findByText('Второй')
    expect(screen.getByText('Первый')).toBeTruthy()
    expect(api.made('GET list?cat=1&page=12')).toHaveLength(1)
  })

  it('a filter and another section ask anew', async () => {
    const api = serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [film(1, 'Первый')], next: '' },
      'GET list?f=0.1': { items: [], next: '' },
      'GET list?cat=2': { items: [film(5, 'Пятый')], next: '' },
    })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Первый')
    fireEvent.change(screen.getByLabelText('Год'), { target: { value: '0.1' } })
    await screen.findByText('Ничего не найдено')
    // the filters run over the whole library: no section is chosen with one
    expect(screen.queryAllByRole('radio', { checked: true })).toHaveLength(0)
    fireEvent.change(screen.getByLabelText('Год'), { target: { value: '' } })
    await screen.findByText('Первый')
    fireEvent.click(screen.getByRole('radio', { name: 'Сериалы' }))
    await screen.findByText('Пятый')
    expect(api.made('GET list?cat=2')).toHaveLength(1)
    expect(where).toContain('cat=2')
  })

  it('searches what is typed once it rests', async () => {
    const api = serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [film(1, 'Первый')], next: '' },
      'GET search?q=%D0%BC%D0%B0%D1%8F%D0%BA': { items: [film(7, 'Маяк')], next: '' },
    })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Первый')
    fireEvent.change(screen.getByLabelText('Поиск'), { target: { value: ' маяк ' } })
    await screen.findByText('Маяк', {}, { timeout: 2000 })
    expect(api.calls.filter((c) => c.path.startsWith('search'))).toHaveLength(1)
  })

  it('the search field follows the address when a folder is opened, and Back', async () => {
    serve({
      'GET catalog': catalog,
      'GET search?q=abc': { items: [{ type: 'folder', ref: 'R', title: 'Папка' }], next: '' },
      'GET list?ref=R': { items: [film(3, 'Внутри')], next: '' },
    })
    let back = () => {}
    const Back = () => {
      const navigate = useNavigate()
      back = () => navigate(-1)
      return null
    }
    page(
      <>
        <Library />
        <Back />
      </>,
      '/addons/portal/library?q=abc',
    )
    const field = () => screen.getByLabelText<HTMLInputElement>('Поиск').value
    fireEvent.click(await screen.findByText('Папка'))
    expect(where).toBe('/addons/portal/library?dir=R')
    expect(field()).toBe('')
    act(() => back())
    expect(where).toBe('/addons/portal/library?q=abc')
    expect(field()).toBe('abc')
    // the same when what is typed has come to rest in between
    const rest = () => act(() => new Promise((r) => setTimeout(r, 700)))
    await rest()
    fireEvent.click(await screen.findByText('Папка'))
    await rest()
    expect(field()).toBe('')
    act(() => back())
    await rest()
    expect(where).toBe('/addons/portal/library?q=abc')
    expect(field()).toBe('abc')
  })

  it('what is typed on while a search starts stays in the field', async () => {
    serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [film(1, 'Первый')], next: '' },
      'GET search?q=ab': { items: [film(7, 'Найдено')], next: '' },
      'GET search?q=abc': { items: [film(8, 'Точнее')], next: '' },
    })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Первый')
    const type = (value: string) => fireEvent.change(screen.getByLabelText('Поиск'), { target: { value } })
    type('ab')
    await waitFor(() => expect(where).toContain('q=ab'), { timeout: 2000 })
    type('abc')
    await screen.findByText('Найдено')
    expect(screen.getByLabelText<HTMLInputElement>('Поиск').value).toBe('abc')
    await screen.findByText('Точнее', {}, { timeout: 2000 })
  })

  it('says when no link is set, and offers the admin the settings', async () => {
    signIn({ isAdmin: true })
    serve({ 'GET catalog': { configured: false, categories: [], filters: [] } })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Ссылка провайдера не задана')
    fireEvent.click(screen.getByText('Настроить'))
    expect(where).toBe('/addons/portal/settings')
  })

  it('opens a film over the grid and resumes it', async () => {
    serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [film(1, 'Первый')], next: '' },
      'GET title?fid=1&follow=1': { type: 'movie', fid: 1, title: 'Первый', year: 1999, duration: 112, imdb: 8, position: { positionMs: 65000, durationMs: 6720000 } },
    })
    page(<Library />, '/addons/portal/library')
    fireEvent.click(await screen.findByText('Первый'))
    await screen.findByText('1999 · 1 ч 52 мин')
    expect(screen.getByText('IMDb 8,0')).toBeTruthy()
    fireEvent.click(screen.getByText('Продолжить с 1:05'))
    expect(where).toBe('/addons/portal/play/1')
    expect(state).toEqual({ startSec: 65 })
  })

  it('a series: resume, seasons and episodes', async () => {
    const season = (fid: number, extra = {}) => ({
      type: 'series',
      fid,
      title: 'Ветер',
      seasons: [
        { fid: 1, number: 1, year: 2010 },
        { fid: 2, number: 2, year: 2011 },
      ],
      episodes: [
        { fid: fid * 100 + 1, number: 1, watched: true },
        { fid: fid * 100 + 2, number: 2, positionMs: 30000 },
      ],
      ...extra,
    })
    serve({
      'GET catalog': catalog,
      'GET list?cat=1': { items: [{ fid: 2, type: 'series', title: 'Ветер', series: 'ветер', seasons: 2 }], next: '' },
      'GET title?fid=2&follow=1': season(2, { resume: { fid: 2, episode: 202, season: 2, number: 2, positionMs: 30000 } }),
      'GET title?fid=1': season(1),
    })
    page(<Library />, '/addons/portal/library')
    await screen.findByText('Сезонов: 2')
    fireEvent.click(screen.getByText('Ветер'))
    await screen.findByText('Продолжить: С2 Э2')
    expect(screen.getByRole('radio', { name: 'Сезон 2' }).getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('radio', { name: 'Сезон 1' }))
    await waitFor(() => expect(screen.queryByText('Продолжить: С2 Э2')).toBeNull())
    // a watched episode starts over
    fireEvent.click(await screen.findByRole('button', { name: /Серия 1/ }))
    expect(where).toBe('/addons/portal/play/1/101')
    expect(state).toEqual({ startSec: 0 })
  })
})

describe('the player', () => {
  const series = {
    type: 'series',
    fid: 2,
    title: 'Ветер',
    seasons: [{ fid: 2, number: 2 }],
    episodes: [
      { fid: 201, number: 1, positionMs: 61000, durationMs: 100000 },
      { fid: 202, number: 2 },
    ],
  }

  it('gives the core player the stream, the place and the next episode', async () => {
    const api = serve({
      'GET title?fid=2': series,
      'POST play': { mode: 'stream', url: '/x', session: 's' },
      'PUT progress': 204,
      'DELETE media/s': 204,
    })
    page(<Player />, '/addons/portal/play/2/201', '/addons/portal/play/:fid/:episode')
    await screen.findByTestId('player')
    const p = player.props
    expect([p.title, p.subtitle, p.startSec, p.next.code]).toEqual(['Ветер', 'Сезон 2, серия 1', 61, 'С2 Э2'])
    await p.start({ id: 0 }, { startSec: 61, caps: { maxHeight: 1080 }, audioIndex: 1, quality: '720p' })
    expect(api.made('POST play')[0].body).toEqual({ fid: 2, episode: 201, quality: '720p', startSec: 61, caps: { maxHeight: 1080 }, audioIndex: 1 })
    await p.stream.saveProgress(62000.4, 100000, true)
    expect(api.made('PUT progress')[0]).toMatchObject({ keepalive: true, body: { fid: 2, episode: 201, positionMs: 62000, durationMs: 100000 } })
    await p.stream.stop('s', false)
    expect(api.made('DELETE media/s')).toHaveLength(1)
    p.stream.onQuality('480p')
    expect(localStorage.getItem('antresol.portal.quality')).toBe('480p')
    act(() => p.next.play())
    expect(where).toBe('/addons/portal/play/2/202')
  })

  it('says why it cannot play', async () => {
    serve({ 'GET title?fid=9': [502, { error: 'Провайдер не отвечает' }] })
    page(<Player />, '/addons/portal/play/9', '/addons/portal/play/:fid')
    await screen.findByText('Провайдер не отвечает')
  })
})

describe('the way «Провайдер»', () => {
  const item = { kind: 'movie', tmdbId: 603 } as any
  function Row({ kind = 'movie', tmdbId = 603 }) {
    const a = useAvailable({ kind, tmdbId })
    return <p>{a === null ? 'asking' : a ? 'offered' : 'not'}</p>
  }

  it('is offered when the library has the title, asked once', async () => {
    const api = serve({ 'GET match?kind=movie&tmdbId=603': { found: true, fid: 11 } })
    render(<Row />)
    await screen.findByText('offered')
    cleanup()
    render(<Row />)
    expect(screen.getByText('offered')).toBeTruthy()
    expect(api.calls).toHaveLength(1)
    expect(runWay(item, () => {})?.props.fid).toBe(11)
  })

  it('is not offered otherwise', async () => {
    serve({ 'GET match?kind=movie&tmdbId=603': { found: false } })
    render(<Row />)
    await screen.findByText('not')
    expect(runWay(item, () => {})).toBeUndefined()
  })

  it('asks nothing for what has no TMDB id', () => {
    const api = serve({})
    render(<Row tmdbId={0} />)
    expect(screen.getByText('not')).toBeTruthy()
    expect(api.calls).toHaveLength(0)
  })
})

describe('an offer of the app', () => {
  const caps = { videoCodecs: ['h264'], audioCodecs: ['aac'], containers: [], maxHeight: 2160 }
  const offer = (ref: string): WayOffer => ({ way: 'watch', ref, caps, fail: vi.fn() })
  const answer = { mode: 'stream', url: '/m', session: 's1', startSec: 65, durationMs: 0, audio: [], audioIndex: -1, subtitles: [], quality: null }
  const movie = { type: 'movie', fid: 102, title: 'Дюна', position: { positionMs: 65000, durationMs: 100000 } }
  const item = { id: 0, kind: 'movie', tmdbId: 42 } as any
  const start = (o: WayOffer, close = vi.fn()) => {
    page(runWay(item, close, o)!, '/title/movie/42', '/title/:kind/:id')
    return close
  }

  it('the way declares which offers it starts', () => {
    expect(registered.get('portal').itemActions[0].offerWay).toBe('watch')
  })

  it('reads the refs the hook hands out', () => {
    expect(parseRef('f:102')).toEqual({ fid: 102, episode: 0, height: 0 })
    expect(parseRef('e:7:9@720')).toEqual({ fid: 7, episode: 9, height: 720 })
    expect(parseRef('s:7')).toBeNull()
    expect(parseRef('f:1:2')).toBeNull()
  })

  it('opens the stream at the saved place, then the player takes it without a second play', async () => {
    const server = serve({ 'GET title?fid=102': movie, 'POST play': answer })
    const o = offer('f:102@1080')
    const close = start(o)
    await waitFor(() => expect(where).toBe('/addons/portal/play/102'))
    expect(close).toHaveBeenCalled()
    expect(state).toEqual({ startSec: 65, maxHeight: 1080 })
    expect(server.made('POST play').map((c) => c.body)).toEqual([{ fid: 102, episode: 0, quality: '', startSec: 65, caps: { ...caps, maxHeight: 1080 } }])
    expect(o.fail).not.toHaveBeenCalled()

    cleanup()
    render(
      <MemoryRouter initialEntries={[{ pathname: '/addons/portal/play/102', state }]}>
        <Routes>
          <Route path="/addons/portal/play/:fid" element={<Player />} />
        </Routes>
      </MemoryRouter>,
    )
    await screen.findByTestId('player')
    expect(player.props.stream.initialQuality).toBe('')
    const file = player.props.parts[0]
    await expect(player.props.start(file, { caps, quality: '', startSec: 65 })).resolves.toEqual(answer)
    expect(server.made('POST play')).toHaveLength(1)
    // a later play (another quality) asks, still within the row's height under «Авто»
    await player.props.start(file, { caps, quality: '', startSec: 70, replaceSession: 's1' })
    expect(server.made('POST play')[1]!.body).toMatchObject({ replaceSession: 's1', caps: { maxHeight: 1080 } })
  })

  it('an episode starts at its own place', async () => {
    const server = serve({
      'GET title?fid=7': { type: 'series', fid: 7, title: 'Сёгун', episodes: [{ fid: 9, number: 2, positionMs: 30000 }] },
      'POST play': answer,
    })
    start(offer('e:7:9'))
    await waitFor(() => expect(where).toBe('/addons/portal/play/7/9'))
    expect(server.made('POST play')[0]!.body).toMatchObject({ fid: 7, episode: 9, startSec: 30 })
  })

  it('tells the app when the stream does not start, and stays', async () => {
    serve({ 'GET title?fid=102': movie, 'POST play': [502, { error: 'нет' }] })
    const o = offer('f:102')
    const close = start(o)
    await waitFor(() => expect(o.fail).toHaveBeenCalled())
    expect(where).toBe('/title/movie/42')
    expect(close).not.toHaveBeenCalled()
  })
})

describe('settings', () => {
  it('saves a link, never shows it, and checks', async () => {
    let saved = false
    const ok = { link: 'portal::[key:••••]http://example.test/…', state: 'ok', categories: 10 }
    const api = serve({
      'GET admin/settings': () => (saved ? ok : { link: '', state: 'unset', categories: 0 }),
      'PUT admin/settings': () => {
        saved = true
        return ok
      },
      'POST admin/check': { ...ok, state: 'down', categories: 0 },
    })
    page(<Settings />, '/addons/portal/settings')
    await screen.findByText('Не настроено')
    const field = screen.getByLabelText('Ссылка') as HTMLInputElement
    expect(field.type).toBe('password')
    fireEvent.change(field, { target: { value: ' portal::[key:k]http://example.test/a ' } })
    fireEvent.click(screen.getByText('Сохранить'))
    await screen.findByText('Работает')
    expect(api.made('PUT admin/settings')[0].body).toEqual({ link: 'portal::[key:k]http://example.test/a' })
    expect(field.value).toBe('')
    expect(screen.getByText('10')).toBeTruthy()
    fireEvent.click(screen.getByText('Проверить'))
    await screen.findByText('Нет ответа')
  })
})
