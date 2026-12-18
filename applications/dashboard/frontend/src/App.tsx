import { useEffect, useRef, useState } from 'react'
import { fileLink, type ConfigFile } from './api'
import { Configuration } from './Configuration'
import { NewResource } from './NewResource'
import { Overview, Reconciliation } from './Overview'
import { Details, Listing } from './Resources'
import { DashboardContext, Header, Icon, Modal, sections, short, Timestamp, type Section } from './ui'
import { canRetain, useInstance } from './useInstance'

type Action =
  | { type: 'latest' | 'discard' }
  | { type: 'navigate'; hash: string }
  | { type: 'draft'; file: ConfigFile }

function route(hash: string) {
  const [key, ...rest] = hash.slice(1).split('/')
  const section = Object.hasOwn(sections, key) ? key as Section : 'overview'
  let selected = ''
  try { selected = decodeURIComponent(rest.join('/')) } catch { /* malformed URL */ }
  return { section, selected }
}

export function App() {
  const main = useRef<HTMLElement>(null)
  const [hash, setHash] = useState(location.hash)
  const { section, selected } = route(hash)
  const [notification, setNotification] = useState('')
  const [selection, setSelection] = useState('')
  const [creating, setCreating] = useState(false)
  const [pending, setPending] = useState<Action>()
  const [draft, setDraft] = useState<ConfigFile | null>(null)
  const [reset, setReset] = useState(0)
  const [saving, setSaving] = useState(false)
  const { state, incoming, refreshing, error, confirmed, refresh, afterCommit, adopt } =
    useInstance(Boolean(draft || creating || section === 'config'), saving)
  const timer = useRef<number | undefined>(undefined)

  function notify(message: string) {
    window.clearTimeout(timer.current)
    setNotification(message)
    timer.current = window.setTimeout(() => setNotification(''), 5500)
  }

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text)
      notify('Copied to clipboard')
    } catch {
      setSelection(text)
    }
  }

  useEffect(() => () => window.clearTimeout(timer.current), [])

  const instance = state?.instance
  useEffect(() => {
    document.title = instance ? sections[section][0] + ' · ' + instance + ' · Chomage' : 'Chomage'
    if (instance) {
      main.current?.focus({ preventScroll: true })
      window.scrollTo(0, 0)
      document.querySelector('#nav [aria-current]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
    }
  }, [instance, section, selected])

  const dirtyPath = draft?.path
  useEffect(() => {
    function onRoute() {
      const next = location.hash
      const target = route(next)
      setCreating(false)
      setSelection('')
      if (saving || target.section === 'config' && target.selected && dirtyPath && target.selected !== dirtyPath) {
        history.replaceState(null, '', hash || '#overview')
        if (!saving) setPending({ type: 'navigate', hash: next })
        return
      }
      setHash(next)
      setPending(undefined)
    }
    function onExit(event: BeforeUnloadEvent) {
      event.preventDefault()
      event.returnValue = true
    }
    window.addEventListener('hashchange', onRoute)
    if (dirtyPath) window.addEventListener('beforeunload', onExit)
    return () => {
      window.removeEventListener('hashchange', onRoute)
      window.removeEventListener('beforeunload', onExit)
    }
  }, [hash, dirtyPath, saving])

  function navigate(next: string) {
    if (next !== location.hash) history.pushState(null, '', next)
    setHash(next)
  }

  function run(action: Action) {
    setPending(undefined)
    setDraft(null)
    setReset(id => id + 1)
    switch (action.type) {
      case 'latest': if (incoming) adopt(incoming); break
      case 'navigate': navigate(action.hash); break
      case 'discard': navigate(dirtyPath && state?.files.some(f => f.path === dirtyPath) ? fileLink(dirtyPath) : '#config'); break
      case 'draft':
        setDraft(action.file)
        navigate(fileLink(action.file.path))
        break
    }
  }

  function confirm(action: Action) {
    if (draft) setPending(action)
    else run(action)
  }

  function committed(revision: string) {
    const message = state?.push ? 'Committed and pushed' : 'Committed locally'
    notify(revision ? message + ' ' + short(revision) : message)
    setDraft(null)
    setReset(id => id + 1)
    afterCommit()
  }

  function view() {
    switch (section) {
      case 'overview': return <Overview />
      case 'plan': return <Reconciliation />
      case 'config': return <Configuration key={reset} selected={selected} draft={draft} change={setDraft}
        onSaving={setSaving} onCommitted={committed} discard={() => confirm({ type: 'discard' })} />
      default: return selected ? <Details kind={section} name={selected} /> : <Listing key={section} kind={section} />
    }
  }

  const retain = state && incoming && draft && canRetain(state, incoming, draft)
  return <>
    <a className="skip" href="#main" onClick={event => { event.preventDefault(); main.current?.focus() }}>Skip to content</a>
    <Header section={section} state={state} copy={copy} dirty={Boolean(draft)} />
    <main className="frame" id="main" tabIndex={-1} ref={main}>
      {state ? <DashboardContext.Provider value={{
        state, copy, refresh, refreshing, changed: Boolean(incoming), create: () => setCreating(true),
      }}>
        {error && <div role="status" className="update-notice warning">
          <Icon name="warning" />
          <div><strong>Refresh unavailable</strong>
            <p>{error} Showing the last response from <Timestamp at={confirmed} />. Automatic retries are active.</p>
          </div>
          <button className="button" onClick={refresh} disabled={refreshing}>Retry now</button>
        </div>}
        {incoming && <div role="status" className="update-notice pending">
          <Icon name="revision" />
          <div><strong>{incoming.revision === state.revision ? 'Instance settings changed'
            : 'New Git revision ' + short(incoming.revision)}</strong>
            <p>{retain ? 'This file is unchanged upstream. You can keep your draft and validate it against the new revision.'
              : draft ? 'Your draft is preserved. Copy it before loading the new version.'
              : 'Load the latest instance to continue editing.'}</p>
          </div>
          {draft && !retain && <button className="button" onClick={() => copy(draft.content)}>Copy draft</button>}
          <button className="button" onClick={() => {
            if (retain) {
              adopt(incoming)
              setReset(id => id + 1)
            } else confirm({ type: 'latest' })
          }}>{retain ? 'Update and keep draft' : 'Load latest'}</button>
        </div>}
        {view()}
        {creating && <NewResource close={() => setCreating(false)} create={file => {
          setCreating(false)
          confirm({ type: 'draft', file })
        }} />}
        {pending && <Modal title="Discard your changes?" close={() => setPending(undefined)}>
          <div className="stack">
            <p className="hint">Your uncommitted changes to {dirtyPath} will be lost.</p>
            <div className="actions end">
              <button data-focus className="button" onClick={() => setPending(undefined)}>Keep editing</button>
              <button className="button danger" onClick={() => run(pending)}>Discard changes</button>
            </div>
          </div>
        </Modal>}
        {selection && <Modal title="Copy selection" close={() => setSelection('')}>
          <textarea data-focus className="copy-fallback" aria-label="Text to copy" readOnly value={selection}
            onFocus={event => event.currentTarget.select()} />
        </Modal>}
      </DashboardContext.Provider> : error ? <div className="card fallback" role="alert">
        <Icon name="warning" />
        <h1>Unable to load the instance</h1>
        <p className="hint">{error}</p>
        <button className="button primary" onClick={refresh}>Try again</button>
      </div> : <div className="initial" role="status">Loading the instance…</div>}
    </main>
    <div id="notifications" role="status" aria-live="polite" aria-atomic="true">{notification}</div>
  </>
}
