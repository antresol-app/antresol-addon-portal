// The addon's web part: its pages, its ways into them and the way «Провайдер»
// of a title's «Смотреть ▾». React, the router and the SDK are the app's own
// (the Vite plugin maps the imports); the UI is the SDK's `ui`. The addon is
// for adults without an age limit: the server refuses anyone else.
import { registerAddon } from '@antresol/addon-sdk'
import { ID } from './api'
import { Library } from './pages/Library'
import { Player } from './pages/Player'
import { Settings } from './pages/Settings'
import { strings, type Key } from './strings'
import { runWay, useAvailable } from './ways'

// a strings key, checked here; the app resolves it
const k = (key: Key): string => key

// `offerWay`: the way of x/app whose offers (ways.offers) this entry starts
// (core 0.8.107; an older app ignores it and never hands an offer)
const way = { label: k('way'), icon: 'play' as const, watchWay: true as const, offerWay: 'watch', useAvailable, run: runWay }

registerAddon(ID, {
  routes: [
    { path: 'library', title: k('library.title'), element: () => <Library /> },
    { path: 'play/:fid', fullWindow: true, title: k('library.title'), element: () => <Player /> },
    { path: 'play/:fid/:episode', fullWindow: true, title: k('library.title'), element: () => <Player /> },
    { path: 'settings', admin: true, title: k('settings.title'), element: () => <Settings /> },
  ],
  manageTiles: [{ label: k('settings.title'), icon: 'antenna', tint: 'purple', group: 'downloads', to: 'settings', admin: true }],
  profileMenu: [{ label: k('menu'), icon: 'film', to: 'library', visible: (u) => !u.isKid && (u.isAdmin || !u.maxRating) }],
  itemActions: [way],
  strings,
})
