import { useState, useSyncExternalStore } from 'react'
import { useSearchParams } from 'react-router'
import { Globe, Network, Pencil, Plus, Route, Waypoints, X } from 'lucide-react'
import { useData } from '@/data'
import { Button, IconButton, Panel } from '@/ui'
import type { EditorTarget } from './Editor'
import { layout } from './layout'
import type { NetworkView } from './routing'
import { trafficPath } from './traffic'
import { CompactPath, TrafficDiagram } from './TrafficDiagram'

const narrow = window.matchMedia('(max-width:760px)')
function subscribe(notify: () => void) {
  narrow.addEventListener('change', notify)
  return () => narrow.removeEventListener('change', notify)
}

const rank = { balancer: 0, dnsRoundRobin: 1, single: 2 }

interface TopologyProps {
  view: NetworkView
  open: (target: EditorTarget) => void
  canRoute: boolean
}

export function Topology({ view, open, canRoute }: TopologyProps) {
  const { apps, dirty, canEdit, count, submitted } = useData()
  const [params, setParams] = useSearchParams()
  const [fullMap, setFullMap] = useState(false)
  const isNarrow = useSyncExternalStore(subscribe, () => narrow.matches)
  const compact = isNarrow && !fullMap
  const filter = view.zones.find((zone) => zone.id === params.get('zone'))
  const order = new Map(view.zones.map((zone, index) => [zone.id, index]))
  const paths = view.routes
    .filter((route) => !filter || route.zoneId === filter.id)
    .sort(
      (a, b) =>
        (order.get(a.zoneId) ?? -1) - (order.get(b.zoneId) ?? -1) ||
        rank[a.distribution] - rank[b.distribution] ||
        a.hostname.localeCompare(b.hostname),
    )
    .map((route) => view.resolve(route))
  const trace = paths.find((path) => path.route.id === params.get('trace'))?.route.id
  const missingFilter = (params.has('zone') && !filter) || (params.has('trace') && !trace)
  const index = Math.max(
    0,
    paths.findIndex((path) => path.route.id === trace),
  )
  const selected = paths[index]
  const brands = new Map(apps.map((app) => [app.id, app]))
  const diagram = paths.map((path) => trafficPath(path, brands.get(path.route.appId), dirty))
  const current = diagram[index]
  const conflicts = paths.filter((path) => path.error)

  function setFilter(zoneId?: string, routeId?: string) {
    const next = new URLSearchParams(params)
    if (zoneId) next.set('zone', zoneId)
    else next.delete('zone')
    if (routeId) next.set('trace', routeId)
    else next.delete('trace')
    setParams(next, { preventScrollReset: true })
  }
  function step(delta: number) {
    const target = paths[(index + delta + paths.length) % paths.length]
    if (target) setFilter(filter?.id, target.route.id)
  }
  const action = canEdit ? 'edit' : 'inspect'
  return (
    <>
      {missingFilter && (
        <div role="status" className="banner">
          The requested zone or route is unavailable in this view.
          <button type="button" className="link" onClick={() => setFilter()}>
            Clear filters
          </button>
        </div>
      )}
      <Panel className="mapPanel">
        <div className="mapBar">
          <div className="row mapTitle">
            <Waypoints size={19} className="purp" />
            <strong>Traffic paths</strong>
            <span className="count">{paths.length}</span>
          </div>
          <div className="row mapControls">
            <select
              id="mapZone"
              aria-label="DNS zone"
              value={filter?.id ?? ''}
              onChange={(event) => setFilter(event.currentTarget.value)}
            >
              <option value="">All zones</option>
              {view.zones.map((zone) => (
                <option key={zone.id} value={zone.id}>
                  {zone.domain}
                </option>
              ))}
            </select>
            {selected && (
              <select
                aria-label="Trace a hostname"
                value={compact ? selected.route.id : (trace ?? '')}
                onChange={(event) => setFilter(filter?.id, event.currentTarget.value)}
              >
                {!compact && <option value="">Trace a route</option>}
                {paths.map(({ route }) => (
                  <option key={route.id} value={route.id}>
                    {route.hostname}
                  </option>
                ))}
              </select>
            )}
            {!compact && (trace || filter) && (
              <IconButton
                icon={X}
                label="Clear filters"
                className="btn square"
                onClick={() => setFilter()}
              />
            )}
          </div>
          {current && (
            <div className="mapSwitch">
              <Button
                icon={fullMap ? Route : Network}
                onClick={() => {
                  if (!fullMap && !trace) setFilter(filter?.id, current.route.id)
                  setFullMap(!fullMap)
                }}
              >
                {fullMap ? 'Path' : 'Map'}
              </Button>
            </div>
          )}
        </div>
        {!current ? (
          <div className="emptyMap">
            <Globe size={30} className="purp" />
            <h3>{filter ? 'No routes in this zone' : 'No routes configured'}</h3>
            <div className="row">
              {filter && (
                <Button icon={Pencil} onClick={() => open(filter)}>
                  {canEdit ? 'Edit zone' : 'View zone'}
                </Button>
              )}
              {canRoute && (
                <Button
                  icon={Plus}
                  variant="primary"
                  onClick={() => open({ kind: 'NewRoute', zoneId: filter?.id })}
                >
                  Add route
                </Button>
              )}
            </div>
          </div>
        ) : compact ? (
          <CompactPath path={current} open={open} step={step} total={paths.length} index={index} />
        ) : (
          <TrafficDiagram diagram={layout(diagram)} open={open} trace={trace} />
        )}
        {current && (
          <div className="mapFoot">
            <Pencil size={14} />
            {isNarrow
              ? 'Tap a resource to ' + action + ' it.'
              : 'Select a resource to ' + action + ' it. Hover to trace connections.'}
            {!compact &&
              (trace ? (
                <button type="button" className="link" onClick={() => open(current.route)}>
                  <Pencil size={16} />
                  {canEdit ? 'Edit route' : 'View route'}
                </button>
              ) : (
                <span className="mapLegend">
                  <span>Public</span>
                  <span>Private</span>
                  {count > 0 && <span>{submitted ? 'Submitted' : 'Draft'}</span>}
                </span>
              ))}
          </div>
        )}
      </Panel>
      {conflicts.map(({ route, error }) => (
        <div role="alert" key={route.id} className="banner error">
          {route.hostname} · {error}
          <button type="button" className="link" onClick={() => open(route)}>
            Inspect route
          </button>
        </div>
      ))}
    </>
  )
}
