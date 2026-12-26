// The admin's page: the provider's link and whether the library takes it.
// The link is a secret: the server sends it back masked.
import { ui } from '@antresol/addon-sdk'
import { useEffect, useState } from 'react'
import { checkLink, errorText, getLinkState, removeLink, saveLink, type LinkState } from '../api'
import { useT } from '../i18n'
import styles from './Settings.module.css'

const { GroupedSection, InlineError, ListRow, ListSelectRow, Sheet, TextField } = ui

export function Settings() {
  const t = useT()
  const [state, setState] = useState<LinkState | null>(null)
  const [typed, setTyped] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState(false)

  useEffect(() => {
    const ac = new AbortController()
    getLinkState(ac.signal).then(setState, (e: unknown) => !ac.signal.aborted && setError(errorText(e)))
    return () => ac.abort()
  }, [])

  const run = (call: () => Promise<LinkState>, done?: () => void) => {
    setBusy(true)
    setError('')
    call()
      .then(
        (s) => {
          setState(s)
          done?.()
        },
        (e: unknown) => setError(errorText(e)),
      )
      .finally(() => setBusy(false))
  }
  const link = typed.trim()
  const submit = () => (link ? run(() => saveLink(link), () => setTyped('')) : run(checkLink))

  return (
    <section aria-labelledby="portal-settings-title">
      <h2 id="portal-settings-title" className={styles.title}>
        {t('settings.title')}
      </h2>
      <GroupedSection>
        <ListRow label={t('settings.link')} wide>
          <form
            className={styles.form}
            onSubmit={(e) => {
              e.preventDefault()
              if (link) submit()
            }}
          >
            <TextField
              label={t('settings.link')}
              hideLabel
              type="password"
              revealable
              autoComplete="off"
              spellCheck={false}
              placeholder={state?.link || 'portal::[key:…]http://…'}
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
            />
          </form>
        </ListRow>
        {state && (
          <ListRow label={t('settings.state')} value={t(`settings.${state.state}`)} />
        )}
        {state?.state === 'ok' && <ListRow label={t('settings.categories')} value={String(state.categories)} />}
        <ListSelectRow
          tone="accent"
          label={link ? t('settings.save') : t('settings.check')}
          disabled={busy || (!link && (!state || state.state === 'unset'))}
          onSelect={submit}
        />
        {state && state.state !== 'unset' && (
          <ListSelectRow tone="destructive" label={t('settings.remove')} disabled={busy} onSelect={() => setRemoving(true)} />
        )}
      </GroupedSection>
      {error && <InlineError className={styles.error}>{error}</InlineError>}
      {removing && (
        <Sheet
          title={t('settings.removeAsk')}
          onCancel={() => setRemoving(false)}
          actions={[
            { label: t('common.cancel'), kind: 'cancel', run: () => setRemoving(false) },
            {
              label: t('settings.removeYes'),
              kind: 'destructive',
              run: () => {
                setRemoving(false)
                run(removeLink, () => setTyped(''))
              },
            },
          ]}
        />
      )}
    </section>
  )
}
