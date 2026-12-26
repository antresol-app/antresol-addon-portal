// A stand-in for @antresol/addon-sdk in the tests (vitest.config.ts aliases it
// here): the names the bundle uses, addonApi over fetch and plain elements for
// `ui`. The tests also take from here what the app would do: sign a profile
// in, record what the player is given and answer the addon's requests.
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { vi } from 'vitest'

type Strings = { ru: Record<string, string>; en: Record<string, string> }
export const registered = new Map<string, any>()
export const registerAddon = (id: string, contributions: { strings?: Strings; [slot: string]: unknown }) => void registered.set(id, contributions)

export function useAddonT(id: string) {
  return useMemo(
    () => (key: string, vars?: Record<string, string | number>) => {
      const text: string = registered.get(id)?.strings?.ru[key] ?? key
      return vars ? text.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m)) : text
    },
    [id],
  )
}

export type Person = { id: number; name: string; isAdmin: boolean; isKid: boolean; lang: 'ru' | 'en'; remote: boolean }
let person: Person | null = null
let people = 0
/** Signs a new profile in (an id nobody had, so nothing is remembered of it). */
export function signIn(over: Partial<Person> = {}): Person {
  person = { id: ++people, name: 'Tester', isAdmin: false, isKid: false, lang: 'ru', remote: false, ...over }
  return person
}
export const useUser = () => person
export const locale = () => 'ru-RU'
export const yieldSession = () => () => {}
export const clock = (sec: number) => `${Math.floor(sec / 60)}:${String(Math.floor(sec % 60)).padStart(2, '0')}`
export function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const id = setTimeout(() => setV(value), ms)
    return () => clearTimeout(id)
  }, [value, ms])
  return v
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message)
  }
}

export function addonApi(id: string) {
  const call = async <T,>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> => {
    const res = await fetch(`/api/addons/${id}/x/${path}`, { method, signal, body: body === undefined ? undefined : JSON.stringify(body) })
    if (res.status === 204) return undefined as T
    const data = await res.json()
    if (!res.ok) throw new ApiError(res.status, data.error)
    return data as T
  }
  return {
    get: <T,>(p: string, signal?: AbortSignal) => call<T>('GET', p, undefined, signal),
    post: <T,>(p: string, body?: unknown) => call<T>('POST', p, body ?? {}),
    put: <T,>(p: string, body?: unknown) => call<T>('PUT', p, body ?? {}),
    del: <T,>(p: string) => call<T>('DELETE', p, {}),
  }
}

type Call = { method: string; path: string; body: any; keepalive: boolean }
type Route = object | number | [number, object] | ((call: Call) => object | number | [number, object])

/**
 * Answers the addon's requests: `routes` by «METHOD path» (the path after x/,
 * with its query). A number is a status with no body. Unknown: 404.
 */
export function serve(routes: Record<string, Route>) {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const call: Call = {
        method: init.method ?? 'GET',
        path: url.replace('/api/addons/portal/x/', ''),
        body: init.body ? JSON.parse(init.body as string) : undefined,
        keepalive: !!init.keepalive,
      }
      calls.push(call)
      const route = routes[`${call.method} ${call.path}`]
      let reply = route === undefined ? ([404, { error: `no route ${call.method} ${call.path}` }] as [number, object]) : typeof route === 'function' ? route(call) : route
      if (typeof reply === 'number') return new Response(null, { status: reply })
      const [status, body] = Array.isArray(reply) ? reply : [200, reply]
      return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
    }),
  )
  const made = (route: string) => calls.filter((c) => `${c.method} ${c.path}` === route)
  return { calls, routes, made }
}

/** What the core's player was last given. */
export const player: { props: any } = { props: null }

export const Icon = ({ name }: { name: string }) => <span data-icon={name} />

export const ui = {
  Artwork: ({ src, fallback = null }: { src?: string | null; fallback?: ReactNode }) => (src ? <img src={src} alt="" /> : <>{fallback}</>),
  Badges: ({ items }: { items?: string[] }) => <>{items?.map((b) => <span key={b}>{b}</span>)}</>,
  Button: ({ variant, size, icon, loading, children, ...rest }: any) => (
    <button type="button" {...rest}>
      {children}
    </button>
  ),
  Chips: ({ label, chips, value, onChange }: { label: string; chips: { value: string; label: string }[]; value: string; onChange: (v: string) => void }) => (
    <div role="radiogroup" aria-label={label}>
      {chips.map((c) => (
        <button key={c.value} type="button" role="radio" aria-checked={c.value === value} onClick={() => onChange(c.value)}>
          {c.label}
        </button>
      ))}
    </div>
  ),
  Select: ({ label, value, options, onChange }: { label: string; value: string; options: { value: string; label: string }[]; onChange: (v: string) => void }) => (
    <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}>
      {options.map((o) => (
        <option key={o.value} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  ),
  TextField: ({ label, hideLabel, onClear, clearLabel, revealable, size, ...rest }: any) => <input aria-label={label} {...rest} />,
  ClampedText: ({ text }: { text: string }) => <p>{text}</p>,
  EmptyState: ({ title, actions }: { title: ReactNode; actions?: ReactNode }) => (
    <div>
      <h2>{title}</h2>
      {actions}
    </div>
  ),
  InlineError: ({ children }: { children: ReactNode }) => <p role="alert">{children}</p>,
  Spinner: () => <span data-testid="spinner" />,
  Skeleton: () => <span data-testid="skeleton" />,
  GroupedSection: ({ children }: { children: ReactNode }) => <ul>{children}</ul>,
  ListRow: ({ label, value, children }: { label: ReactNode; value?: ReactNode; children?: ReactNode }) => (
    <li>
      <span>{label}</span> <span>{value}</span>
      {children}
    </li>
  ),
  ListSelectRow: ({ label, hint, disabled, onSelect }: { label: ReactNode; hint?: ReactNode; disabled?: boolean; onSelect: () => void }) => (
    <li>
      <button type="button" disabled={disabled} onClick={onSelect}>
        {label}
        {hint && <small> {hint}</small>}
      </button>
    </li>
  ),
  Sheet: ({ title, actions = [], onCancel, children }: any) => (
    <div role="dialog" aria-label={title}>
      <button type="button" onClick={onCancel}>
        ×
      </button>
      {children}
      {actions.map((a: any) => (
        <button key={a.label} type="button" onClick={a.run}>
          {a.label}
        </button>
      ))}
    </div>
  ),
  Player: (props: any) => {
    player.props = props
    return <video data-testid="player" />
  },
}
