import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Bell,
  ChevronRight,
  ChevronsUpDown,
  CircleCheck,
  GitBranch,
  GitCompare,
  Menu,
  PanelLeft,
  Search,
  Settings,
} from 'lucide-react'
import { Link, NavLink, useLocation } from 'react-router'
import { useData } from '@/data'
import { IconButton } from '@/ui'
import { pages, sidebarPages, bottomPages } from './navigation'
import { SearchDialog } from './SearchDialog'

export function Brand() {
  return (
    <Link className="brand" to="/overview">
      <img width={32} height={34} src="/chomage.svg" alt="" />
      Chomage
    </Link>
  )
}

function Breadcrumb() {
  const { pathname } = useLocation()
  const { apps } = useData()
  const [, section, id, sub] = pathname.split('/')
  const page = pages.find((page) => page.path === '/' + (section || 'overview'))
  const arrow = <ChevronRight size={15} className="dim desktop" />
  const label = page?.label ?? 'Not found'
  if (id && (section === 'applications' || section === 'nodes')) {
    const name = apps.find((a) => a.id === id)?.name ?? id
    return (
      <>
        <Link className="dim" to={'/' + section}>
          {label}
        </Link>
        {id === 'add' ? (
          <>
            <ChevronRight size={15} className="dim" />
            <Link className="dim" to="/applications/add">
              Catalog
            </Link>
            {sub && (
              <>
                {arrow}
                <span className="desktop">Setup</span>
              </>
            )}
          </>
        ) : (
          <>
            {arrow}
            <span className="desktop cut">{name}</span>
          </>
        )}
      </>
    )
  }
  return (
    <>
      <span className="dim desktop">{page?.group}</span>
      {arrow}
      {label}
    </>
  )
}

function ReviewButton() {
  const { count, history, review, snapshot, submitted } = useData()
  return count ? (
    <button
      className="btn primary changeBtn"
      onClick={review}
      aria-label={
        submitted ? 'View submission' : 'Review ' + count + (count === 1 ? ' change' : ' changes')
      }
    >
      <GitCompare size={16} />
      <span className="desktop">{submitted ? 'View submission' : 'Review changes'}</span>
      <strong>{count}</strong>
    </button>
  ) : (
    <button
      className="branch"
      onClick={() => history()}
      aria-label={'View history for ' + snapshot.branch}
    >
      <GitBranch size={16} />
      <span className="desktop">{snapshot.branch}</span>
      {snapshot.appliedRevision === snapshot.revision && <CircleCheck size={15} className="good" />}
    </button>
  )
}

function Sidebar({ alerts, account }: { alerts: number; account: () => void }) {
  const { name, role, initials } = useData().snapshot.account
  return (
    <>
      <Brand />
      <nav aria-label="Dashboard">
        {[...new Set(sidebarPages.map((p) => p.group))].map((group) => (
          <div key={group}>
            <div className="group">{group}</div>
            {sidebarPages
              .filter((p) => p.group === group)
              .map((page) => (
                <NavLink className="nav" to={page.path} key={page.path}>
                  <page.icon size={18} />
                  {page.label}
                  {page.path === '/alerts' && alerts > 0 && <span className="counter">{alerts}</span>}
                </NavLink>
              ))}
          </div>
        ))}
      </nav>
      <div className="foot">
        <NavLink to="/settings" className="nav">
          <Settings size={18} />
          Settings
        </NavLink>
        <button className="account" onClick={account}>
          <div className="avatar">{initials}</div>
          <span className="cut">
            {name}
            <small>{role}</small>
          </span>
          <ChevronsUpDown size={16} className="dim" />
        </button>
      </div>
    </>
  )
}

export function Shell({
  children,
  account,
  alerts,
}: {
  children: ReactNode
  account: () => void
  alerts: number
}) {
  const [collapsed, setCollapsed] = useState(false)
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState(false)
  const drawer = useRef<HTMLElement>(null)
  const { pathname } = useLocation()
  useEffect(() => {
    setOpen(false)
    setSearch(false)
    window.scrollTo(0, 0)
    document.title =
      (pages.find((page) => pathname.startsWith(page.path))?.label ?? 'Dashboard') + ' · Chomage'
  }, [pathname])
  useEffect(() => {
    function handle(event: KeyboardEvent) {
      if (document.querySelector('dialog[open]')) return
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault()
        setSearch(true)
      }
      if (event.key === 'Escape') setOpen(false)
    }
    window.addEventListener('keydown', handle)
    return () => window.removeEventListener('keydown', handle)
  }, [])
  useEffect(() => {
    if (!open) return
    const previous = document.activeElement
    drawer.current?.querySelector('a')?.focus()
    const viewport = window.matchMedia('(max-width:880px)')
    const close = () => setOpen(false)
    viewport.addEventListener('change', close)
    return () => {
      viewport.removeEventListener('change', close)
      if (previous instanceof HTMLElement) previous.focus({ preventScroll: true })
    }
  }, [open])
  return (
    <div className={open ? 'opened' : collapsed ? 'closed' : ''}>
      <aside ref={drawer} onClick={() => setOpen(false)}>
        <Sidebar alerts={alerts} account={account} />
      </aside>
      <button type="button" className="scrim" onClick={() => setOpen(false)} aria-label="Close menu" />
      <main inert={open}>
        <header className="spread">
          <div className="row crumb">
            <IconButton
              icon={PanelLeft}
              label="Toggle sidebar"
              className="icon desktop"
              onClick={() => setCollapsed(!collapsed)}
            />
            <IconButton
              icon={Menu}
              label="Open menu"
              className="icon mobile"
              onClick={() => setOpen(true)}
            />
            <span className="sep desktop" />
            <Breadcrumb />
          </div>
          <div className="row actions">
            <button className="searchbox" aria-label="Search" onClick={() => setSearch(true)}>
              <Search size={16} />
              <span>Search...</span>
              <kbd>⌘ K</kbd>
            </button>
            <Link to="/alerts" aria-label="Alerts" className={'icon ' + (alerts ? 'bell' : '')}>
              <Bell size={19} />
            </Link>
            <span className="sep desktop" />
            <ReviewButton />
          </div>
        </header>
        <div className="content">{children}</div>
      </main>
      <nav className="bottom" aria-label="Quick access" inert={open}>
        {bottomPages.map((page) => (
          <NavLink
            key={page.path}
            to={page.path}
            className={({ isActive }) => (isActive ? 'purp' : 'dim')}
          >
            <page.icon size={16} />
            {page.path === '/applications' ? 'Apps' : page.label}
          </NavLink>
        ))}
        <button className="dim" onClick={() => setOpen(true)}>
          <Menu size={16} />
          More
        </button>
      </nav>
      {search && <SearchDialog close={() => setSearch(false)} />}
    </div>
  )
}
