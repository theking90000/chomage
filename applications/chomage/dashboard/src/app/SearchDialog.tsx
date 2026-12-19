import { useState } from 'react'
import { Box, Globe, Plus, Search, Server } from 'lucide-react'
import { Link } from 'react-router'
import { useData } from '@/data'
import { Dialog, Empty, Logo } from '@/ui'

import { appPath, appTabs, nodePath, nodeTabs } from '@/features/resources/navigation'
import { pages } from './navigation'

export function SearchDialog({ close }: { close: () => void }) {
  const { apps, resources, snapshot } = useData()
  const [query, setQuery] = useState('')
  const targets = [
    { label: 'Add app', path: '/applications/add', group: 'Catalog', icon: Plus },
    ...snapshot.templates.map((t) => ({
      label: t.name,
      path: '/applications/add/' + t.id,
      group: 'Catalog',
      app: t,
      icon: Box,
    })),
    ...pages.map((page) => ({ ...page, group: 'Page' })),
    ...apps.flatMap((app) =>
      appTabs(app).map((tab) => ({
        label: tab.id === 'overview' ? app.name : app.name + ' · ' + tab.label,
        group: 'App',
        app,
        icon: Box,
        path: appPath(app.id, tab.id),
      })),
    ),
    ...snapshot.nodes.flatMap((node) =>
      nodeTabs.map((tab) => ({
        label: tab.id === 'overview' ? node.id : node.id + ' · ' + tab.label,
        group: 'Node',
        icon: Server,
        path: nodePath(node.id, tab.id),
      })),
    ),
    ...resources
      .filter((r) => r.kind === 'HTTPRoute')
      .map((r) => ({
        label: r.hostname,
        group: 'Route',
        icon: Globe,
        path: '/network?edit=HTTPRoute/' + encodeURIComponent(r.id),
      })),
  ]
  const words = query.toLowerCase().trim().split(/\s+/)
  const results = targets.filter((t) =>
    words.every((word) => (t.label + ' ' + t.group + ' ' + t.path).toLowerCase().includes(word)),
  )
  return (
    <Dialog
      title={
        <>
          <Search size={18} />
          Search
        </>
      }
      onClose={close}
    >
      <div
        className="searchResults"
        onKeyDown={(event) => {
          const links = Array.from(event.currentTarget.querySelectorAll('a'))
          const index = links.findIndex((link) => link === event.target)
          if (event.key === 'Enter' && index === -1) links[0]?.click()
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault()
            const next = index + (event.key === 'ArrowDown' ? 1 : -1)
            if (next < 0) event.currentTarget.querySelector('input')?.focus()
            else links[next]?.focus()
          }
        }}
      >
        <input
          data-focus
          type="search"
          aria-label="Search resources"
          placeholder="Find an application, node or page..."
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        {results.map((t) => (
          <Link className="result" key={t.path} to={t.path} onClick={close}>
            {'app' in t ? <Logo app={t.app} /> : <t.icon size={17} />}
            <span className="cut">{t.label}</span>
            <small>{t.group}</small>
          </Link>
        ))}
        {!results.length && <Empty>No matching resources</Empty>}
      </div>
    </Dialog>
  )
}
