import { useState, type ReactNode } from 'react'
import { Link, NavLink, useParams, useSearchParams } from 'react-router'
import { Globe, Network, Plus, Server } from 'lucide-react'
import { useData } from '@/data'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Button, Empty, Item, Panel, Search } from '@/ui'
import { gatewayName } from './model'
import { RouteRows, WireGuard } from './ResourceRoutes'
import { hasGatewayProvider } from './routing'
import { Topology } from './Topology'
import { useEditor } from './useEditor'

const tabs = [
  ['/network', 'Topology'],
  ['/network/routes', 'Routes'],
  ['/network/zones', 'DNS zones'],
  ['/network/ingress', 'Ingress nodes'],
  ['/network/wireguard', 'WireGuard'],
] as const

type EditorProps = Pick<ReturnType<typeof useEditor>, 'view' | 'open'>

function Routes({ view, open }: EditorProps) {
  const [query, setQuery] = useState('')
  const paths = view.routes.map((route) => view.resolve(route))
  const results = paths.filter(({ route, nodes }) =>
    [route.hostname, route.appId, ...nodes.map((node) => node.nodeId)]
      .join(' ')
      .toLowerCase()
      .includes(query.trim().toLowerCase()),
  )
  return (
    <Panel
      title="HTTP routes"
      action={paths.length > 8 && <Search label="Filter routes" value={query} onChange={setQuery} />}
    >
      {!paths.length ? (
        <Empty>No routes configured.</Empty>
      ) : results.length ? (
        <RouteRows paths={results} onOpen={open} />
      ) : (
        <Empty>
          No matching routes.{' '}
          <button className="link" onClick={() => setQuery('')}>
            Clear filter
          </button>
        </Empty>
      )}
    </Panel>
  )
}

function Zones({ view, open }: EditorProps) {
  const { dirty, submitted } = useData()
  const label = submitted ? 'Submitted' : 'Draft'
  return (
    <Panel title="Managed zones">
      {!view.zones.length && <Empty>No DNS zones configured.</Empty>}
      {view.zones.map((zone) => {
        const total = view.routes.filter((route) => route.zoneId === zone.id).length
        return (
          <Item
            key={zone.id}
            icon={Globe}
            title={zone.domain}
            subtitle={
              zone.provider +
              ' · ' +
              (zone.scope === 'public' ? 'Public' : 'Private') +
              ' · TTL ' +
              zone.ttl +
              's'
            }
            end={<span className="count">{dirty(zone) ? label : routeCount(total)}</span>}
            onClick={() => open(zone)}
          />
        )
      })}
    </Panel>
  )
}

function routeCount(total: number) {
  return total + (total === 1 ? ' route' : ' routes')
}

function Ingress({ view, open }: EditorProps) {
  const { dirty, submitted } = useData()
  const label = submitted ? 'Submitted' : 'Draft'
  const paths = view.routes.map((route) => view.resolve(route))
  return (
    <>
      <Panel title="Ingress endpoints">
        {!view.endpoints.length && <Empty>No ingress endpoints configured.</Empty>}
        {view.endpoints.map((node) => (
          <Item
            key={node.id}
            icon={Server}
            title={node.nodeId}
            subtitle={(node.publicAddress || 'Private only') + ' · ' + node.privateAddress}
            end={
              <span className="count">
                {dirty(node)
                  ? label
                  : routeCount(paths.filter((path) => path.nodes.includes(node)).length)}
              </span>
            }
            onClick={() => open(node)}
          />
        ))}
      </Panel>
      <Panel title="Shared load balancers">
        {!view.gateways.length && <Empty>No shared load balancers configured.</Empty>}
        {view.gateways.map((item) => (
          <Item
            key={item.id}
            icon={Network}
            title={gatewayName(item)}
            subtitle={item.address}
            onClick={() => open(item)}
            end={
              <span className="count">
                {dirty(item) ? label : routeCount(paths.filter((path) => path.gateway === item).length)}
              </span>
            }
          />
        ))}
      </Panel>
    </>
  )
}

function NetworkTab({ tab }: { tab: string }) {
  const { canEdit, snapshot } = useData()
  const { view, open, editor } = useEditor()
  const [params] = useSearchParams()
  const canExpose = view.applications.some((app) => app.installation?.access !== 'Internal')
  const gateway = hasGatewayProvider(snapshot)
  const canRoute = canEdit && gateway && canExpose && view.zones.length > 0
  const showActions = tab === 'topology' || tab === 'routes'
  const zoneId = tab === 'topology' ? (params.get('zone') ?? undefined) : undefined
  let body: ReactNode
  switch (tab) {
    case 'topology':
      body = <Topology view={view} open={open} canRoute={canRoute} />
      break
    case 'routes':
      body = <Routes view={view} open={open} />
      break
    case 'zones':
      body = <Zones view={view} open={open} />
      break
    case 'ingress':
      body = <Ingress view={view} open={open} />
      break
    case 'wireguard':
      body = <WireGuard />
      break
    default:
      body = (
        <Empty>
          Unknown network section.{' '}
          <Link to="/network" className="link">
            Open topology
          </Link>
        </Empty>
      )
  }

  return (
    <>
      <div className="spread">
        <h1>Network</h1>
        {canEdit && (
          <div className="row">
            {(tab === 'topology' || tab === 'zones') && (
              <Button
                variant={tab === 'zones' ? 'primary' : 'secondary'}
                icon={Plus}
                onClick={() => open({ kind: 'NewZone' })}
              >
                Add zone
              </Button>
            )}
            {showActions && (
              <Button
                disabled={!canRoute}
                icon={Plus}
                variant="primary"
                onClick={() => open({ kind: 'NewRoute', zoneId })}
              >
                Add route
              </Button>
            )}
          </div>
        )}
      </div>
      <nav className="subnav netNav" aria-label="Network sections">
        {tabs.map(([to, label]) => (
          <NavLink key={to} to={to} end className={({ isActive }) => (isActive ? 'chosen' : '')}>
            {label}
          </NavLink>
        ))}
      </nav>
      <div className="stack">
        {canEdit && showActions && !canRoute && (
          <div className="banner">
            {!gateway ? (
              'No gateway provider is available.'
            ) : !canExpose ? (
              <>
                A route needs an application with HTTP access.{' '}
                <Link to="/applications/add" className="link">
                  Add app
                </Link>
              </>
            ) : (
              <>
                A route needs a managed DNS zone.{' '}
                <Link to="/network/zones" className="link">
                  Manage zones
                </Link>
              </>
            )}
          </div>
        )}
        {body}
        <ReviewStrip />
      </div>
      {editor}
    </>
  )
}

export default function NetworkPage() {
  const { tab = 'topology' } = useParams()
  return <NetworkTab key={tab} tab={tab} />
}
