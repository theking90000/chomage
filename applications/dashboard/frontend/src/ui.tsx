import { createContext, useContext, useEffect, useRef, type ReactNode } from 'react'
import { canCreate, canEdit, observed, type Instance, type Kind } from './api'

type Glyph = 'overview' | 'machine' | 'service' | 'sync' | 'plan' | 'config' | 'revision' | 'branch'
  | 'copy' | 'check' | 'warning' | 'info' | 'plus' | 'close' | 'next' | 'forward' | 'back' | 'clock'
  | 'search' | 'edit' | 'lock' | 'file' | 'talos' | 'kubernetes'

export const sections = {
  overview: ['Overview', 'overview'],
  machines: ['Machines', 'machine'],
  services: ['Services', 'service'],
  plan: ['Reconciliation', 'plan'],
  config: ['Configuration', 'config'],
} as const
export type Section = keyof typeof sections
export type Tone = 'warning' | 'success' | 'pending' | 'neutral'
export const count = (n: number, noun: string) => n + ' ' + noun + (n === 1 ? '' : 's')
export const short = (revision: string) => revision.slice(0, 9)

interface Dashboard {
  state: Instance
  refresh: () => void
  refreshing: boolean
  changed: boolean
  create: (kind?: Kind) => void
  copy: (text: string) => void
}

export const DashboardContext = createContext<Dashboard | null>(null)
export function useDashboard() {
  const context = useContext(DashboardContext)
  if (!context) throw new Error('Missing dashboard context')
  return context
}

export function Icon({ name, extra = '' }: { name: Glyph; extra?: string }) {
  return <svg className={'icon ' + extra} viewBox="0 0 24 24" aria-hidden="true" focusable="false">
    <use href={'#i-' + name} />
  </svg>
}

export function Header({ section, dirty, state, copy }: {
  section: Section; dirty: boolean; state?: Instance; copy: (text: string) => void
}) {
  const editable = state && canEdit(state)
  const role = editable ? (state.push ? 'Git push enabled' : 'Local commits') : 'Read only'
  return <header className="masthead">
    <div className="frame">
      <div className="topline">
        <a className="brand" href="#overview" aria-label="Chomage overview">
          <svg width="32" height="32" viewBox="0 0 32 32" fill="none" aria-hidden="true">
            <path fill="currentColor" d="M15.9 1 29 8.5v5.3L15.9 6.4 7.5 11.2v9.6l8.4 4.8 13.1-7.5v5.4L15.9 31l-13-7.5v-15z" />
            <path fill="currentColor" d="M15.9 10.1 26.3 16l-10.4 6-5.3-3v-6z" />
          </svg>
          Chomage
        </a>
        {state && <>
          <span className="instance">{state.instance}</span>
          <div className="context">
            {state.revision && <button className="revision" title={'Copy revision ' + state.revision}
              aria-label="Copy Git revision" onClick={() => copy(state.revision)}>
              <Icon name="revision" /><code>{short(state.revision)}</code><Icon name="copy" />
            </button>}
            <span className="role"><Icon name={editable ? 'edit' : 'lock'} />{role}</span>
          </div>
        </>}
      </div>
      {state && <nav aria-label="Main" id="nav">
        {(Object.keys(sections) as Section[]).map(key => {
          const [title, glyph] = sections[key]
          return <a key={key} href={'#' + key} aria-label={title} aria-current={section === key ? 'page' : undefined}>
            <Icon name={glyph} />
            <span className="nav-title">{title}</span>
            <span className="nav-short">{key === 'plan' ? 'Plan' : key === 'config' ? 'Files' : title}</span>
            {(key === 'machines' || key === 'services') && <span className="nav-count">{state[key].length}</span>}
            {key === 'plan' && state.blockers.length > 0 && <span className="nav-alert">{state.blockers.length}</span>}
            {key === 'config' && dirty && <span className="unsaved">Draft</span>}
          </a>
        })}
      </nav>}
    </div>
  </header>
}

export function ObservedAt() {
  const { state } = useDashboard()
  if (!observed(state)) return <span className="observation"><Icon name="clock" />No machine observation recorded</span>
  return <span className="observation">
    <Icon name="clock" />Machines observed <Timestamp at={state.observedAt} />
  </span>
}

export function Timestamp({ at }: { at: string }) {
  const formatted = new Intl.DateTimeFormat('en-GB', {
    day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', timeZone: 'UTC',
  }).format(new Date(at))
  return <time dateTime={at} title={at}>{formatted} UTC</time>
}

interface SectionProps {
  title: ReactNode
  extra?: ReactNode
  children?: ReactNode
  className?: string
}

export function Heading({ title, children, extra }: SectionProps) {
  const { refresh, refreshing } = useDashboard()
  return <div className="page-title">
    <div className="page-label"><h1>{title}</h1>{children}</div>
    <div className="actions">
      <button className={'button square' + (refreshing ? ' spinning' : '')} disabled={refreshing}
        aria-label="Refresh instance" title="Refresh instance · Checks every 30 seconds" onClick={refresh}>
        <Icon name="sync" />
      </button>
      {extra}
    </div>
  </div>
}

export function Panel({ title, extra, children, className = '' }: SectionProps) {
  return <section className={'card ' + className}>
    <div className="card-heading"><h2>{title}</h2>{extra}</div>{children}
  </section>
}

export function Definitions({ rows }: { rows: [string, ReactNode][] }) {
  return <dl className="details">{rows.map(([name, value]) =>
    <div className="pair" key={name}><dt>{name}</dt><dd>{value || '—'}</dd></div>)}
  </dl>
}

export function FileAction({ path, small }: { path: string; small?: boolean }) {
  const { state } = useDashboard()
  if (!state.files.some(f => f.path === path)) return null
  const editing = canEdit(state)
  const label = editing ? 'Edit configuration' : 'View configuration'
  return small ? <a href={'#config/' + path} className="icon-button" title={label} aria-label={label}>
    <Icon name={editing ? 'edit' : 'file'} />
  </a> : <a className="button primary" href={'#config/' + path}><Icon name="file" />{label}</a>
}

export function AddButton({ kind, compact }: { kind?: Kind; compact?: boolean }) {
  const { state, create, changed } = useDashboard()
  if (!canCreate(state) || changed) return null
  const name = kind === 'machines' ? 'machine' : kind === 'services'
    ? state.gitops.branch === 'main' ? 'service input' : 'service' : 'resource'
  return <button className={compact ? 'button compact' : 'button primary'} onClick={() => create(kind)}>
    <Icon name="plus" />{compact ? 'Add ' : 'New '}{name}
  </button>
}

interface ModalProps {
  title: string
  children: ReactNode
  close: () => void
  busy?: boolean
  wide?: boolean
}

export function Modal({ title, children, close, busy, wide }: ModalProps) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const node = ref.current!
    node.showModal()
    node.querySelector<HTMLElement>('[data-focus]')?.focus()
    return () => node.close()
  }, [])
  return <dialog ref={ref} aria-labelledby="dialog-title" className={wide ? 'wide' : undefined}
    onCancel={event => { event.preventDefault(); if (!busy) close() }}>
    <div className="dialog-heading">
      <h2 id="dialog-title">{title}</h2>
      <button className="icon-button" aria-label="Close" disabled={busy} onClick={close}><Icon name="close" /></button>
    </div>
    {children}
  </dialog>
}
