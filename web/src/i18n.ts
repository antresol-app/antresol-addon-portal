// t(key, vars) over the addon's strings in the interface language.
import { useAddonT } from '@antresol/addon-sdk'
import { ID } from './api'
import type { Key } from './strings'

export type T = (key: Key, vars?: Record<string, string | number>) => string

export const useT = (): T => useAddonT(ID) as T
