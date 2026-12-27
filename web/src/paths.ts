/** The addon's pages. */
export const libraryPath = '/addons/portal/library'
export const settingsPath = '/addons/portal/settings'
export const playPath = (fid: number, episode = 0) => `/addons/portal/play/${fid}${episode ? `/${episode}` : ''}`

/** What the player is told when a title sheet opens it. */
export interface PlayState {
  /** Where to start, seconds (else the saved place). */
  startSec?: number
  /** An offer of a lower picture: no quality above this height while the player chooses («Авто»). */
  maxHeight?: number
}
