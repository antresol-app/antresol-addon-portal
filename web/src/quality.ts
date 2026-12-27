// The quality chosen last in the player, on this device ('': the player's own «Авто»).
const QUALITY = 'antresol.portal.quality'

export const savedQuality = () => {
  try {
    return localStorage.getItem(QUALITY) ?? ''
  } catch {
    return ''
  }
}

export const keepQuality = (q: string) => {
  try {
    localStorage.setItem(QUALITY, q)
  } catch {
    /* private mode */
  }
}
