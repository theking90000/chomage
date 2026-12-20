import type { ReactNode } from 'react'
import { LayoutGrid, List, Plus } from 'lucide-react'
import { Link } from 'react-router'
import { useData } from '@/data'
import { Empty, Panel, Search } from '@/ui'
import { DraftInstalls } from '@/features/install/DraftInstalls'
import { AppCard, AppTable } from './AppRows'
import { NodeCard, NodeTable } from './NodeRows'
import { NoMatches, useFilters, usePage } from './filters'
import { ordered } from './Sort'
import { applicationViews, appStatus, nodeViews } from './model'

function AddApp({ className }: { className: string }) {
  return (
    <Link to="/applications/add" className={'btn primary ' + className}>
      <Plus size={16} />
      Add app
    </Link>
  )
}

function CatalogHeader({
  title,
  count,
  grid,
  children,
}: {
  title: 'Applications' | 'Nodes'
  count: number
  grid: boolean
  children?: ReactNode
}) {
  const { text, search, update } = useFilters()
  const apps = title === 'Applications'
  return (
    <div className="spread catalogHead">
      <div className="spread appHead">
        <h1 className="row">
          {title}
          <span className="count">{count}</span>
        </h1>
        {apps && <AddApp className="addMobile" />}
      </div>
      <div className="row right">
        <Search label={apps ? 'Find an app' : 'Find a node'} value={text} onChange={search} />
        {children}
        <div className="seg" role="group" aria-label="Layout">
          <button
            title="List view"
            aria-label="List view"
            aria-pressed={!grid}
            onClick={() => update({ view: 'list' })}
          >
            <List size={17} />
          </button>
          <button
            title="Grid view"
            aria-label="Grid view"
            aria-pressed={grid}
            onClick={() => update({ view: 'grid' })}
          >
            <LayoutGrid size={17} />
          </button>
        </div>
        {apps && <AddApp className="addDesktop" />}
      </div>
    </div>
  )
}

export function Applications() {
  const data = useData()
  const { query, matches, update } = useFilters()
  const category = query.get('category')
  const grid = query.get('view') !== 'list'
  const categories = new Set(data.apps.map((app) => app.category))
  if (category) categories.add(category)
  const filtered = data.apps.filter(
    (app) =>
      (!category || app.category === category) && matches([app.name, app.id, app.category].join(' ')),
  )
  const sorted = ordered(applicationViews(data, filtered), query.get('sort'), {
    name: (view) => view.app.name,
    pods: (view) => view.ready,
    status: appStatus,
  })
  const { visible, pagination } = usePage(sorted, 24)

  return (
    <>
      <CatalogHeader title="Applications" grid={grid} count={data.apps.length}>
        <select
          aria-label="Category"
          value={category ?? ''}
          onChange={(event) => update({ category: event.target.value })}
        >
          <option value="">All</option>
          {[...categories].map((option) => (
            <option key={option}>{option}</option>
          ))}
        </select>
      </CatalogHeader>
      <DraftInstalls />
      {!data.apps.length ? (
        <Empty>
          No applications yet.{' '}
          <Link className="link" to="/applications/add">
            Browse the catalog
          </Link>
        </Empty>
      ) : !visible.length ? (
        <NoMatches onClear={() => update({ category: undefined, q: undefined })} />
      ) : grid ? (
        <div className="catalog">
          {visible.map((view) => (
            <AppCard key={view.app.id} view={view} />
          ))}
        </div>
      ) : (
        <Panel>
          <AppTable views={visible} sortable />
        </Panel>
      )}
      {pagination}
    </>
  )
}

export function Nodes() {
  const data = useData()
  const { query, matches, update } = useFilters()
  const grid = query.get('view') === 'grid'
  const filtered = nodeViews(data).filter(({ node }) =>
    matches([node.id, node.vendor, node.architecture, node.role, node.ip].join(' ')),
  )
  const sorted = ordered(filtered, query.get('sort'), {
    name: (view) => view.node.id,
    role: (view) => view.node.role,
    pods: (view) => view.pods.length,
    cpu: (view) => view.node.cpuPercent,
    memory: (view) => view.memoryPercent ?? -1,
    status: (view) => Number(view.node.ready),
  })
  const { visible, pagination } = usePage(sorted, 24)
  return (
    <>
      <CatalogHeader title="Nodes" grid={grid} count={data.snapshot.nodes.length} />
      {!data.snapshot.nodes.length ? (
        <Empty>No nodes in this cluster yet.</Empty>
      ) : !visible.length ? (
        <NoMatches onClear={() => update({ q: undefined })} />
      ) : grid ? (
        <div className="catalog">
          {visible.map((view) => (
            <NodeCard key={view.node.id} view={view} />
          ))}
        </div>
      ) : (
        <NodeTable views={visible} />
      )}
      {pagination}
    </>
  )
}
