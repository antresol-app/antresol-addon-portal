import { clock } from '@antresol/addon-sdk'
import type { T } from './i18n'

/** «1 ч 52 мин». */
export function length(t: T, minutes: number): string {
  if (minutes <= 0) return ''
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  return h > 0 ? t('title.hours', { h, m }) : t('title.minutes', { m })
}

export const at = (ms: number) => clock(ms / 1000)
