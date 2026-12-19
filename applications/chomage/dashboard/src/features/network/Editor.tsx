import { ArrowLeftRight, Globe } from 'lucide-react'
import { useData, type Application } from '@/data'
import { Button, Dialog, Empty, Item, Panel } from '@/ui'
import { AppEditor } from './AppEditor'
import { EndpointEditor } from './EndpointEditor'
import { RouteEditor } from './RouteEditor'
import { ZoneEditor } from './ZoneEditor'
import { distributions, type HTTPRoute, type NetworkResource } from './model'
import { newRoute, type NetworkView } from './routing'
import './network.css'

export type EditorTarget =
  | NetworkResource
  | Application
  | { kind: 'NewRoute'; appId?: string; zoneId?: string }
  | { kind: 'NewZone' }
  | { kind: 'Group'; routes: HTTPRoute[] }

export function Editor({
  view,
  target,
  onOpen,
  onClose,
  lockApp,
}: {
  view: NetworkView
  target: EditorTarget
  onOpen: (target: EditorTarget) => void
  onClose: () => void
  lockApp?: boolean
}) {
  const { stage, remove, dirty, submitted, notify, resources, snapshot } = useData()

  function save(item: Application | NetworkResource) {
    stage(item)
    onClose()
    notify('Draft updated')
  }

  function discard(item: NetworkResource) {
    remove(item)
    onClose()
    const existing = snapshot.desired.some((entry) => entry.kind === item.kind && entry.id === item.id)
    notify(existing ? 'Removal staged' : 'Draft creation discarded')
  }

  function related(routes: HTTPRoute[], zone = false) {
    return (
      <Panel title={zone ? 'Routes in this zone' : 'Connected routes'}>
        {!routes.length && <Empty>No connected routes.</Empty>}
        {routes.map((route) => (
          <Item
            key={route.id}
            icon={Globe}
            title={route.hostname}
            subtitle={
              zone
                ? view.resolve(route).records.join(' · ')
                : distributions[route.distribution] + ' · ' + route.appId
            }
            end={dirty(route) && <span className="count">{submitted ? 'Submitted' : 'Draft'}</span>}
            onClick={() => onOpen(route)}
          />
        ))}
      </Panel>
    )
  }

  switch (target.kind) {
    case 'NewRoute': {
      const appId =
        target.appId ??
        view.applications.find((app) => app.installation?.access !== 'Internal')?.id ??
        ''
      return (
        <RouteEditor
          initial={newRoute(appId, resources, target.zoneId)}
          editing={false}
          lockApp={lockApp || !!target.appId}
          view={view}
          onSave={save}
          onClose={onClose}
        />
      )
    }
    case 'HTTPRoute':
      return (
        <RouteEditor
          initial={target}
          editing
          lockApp={lockApp}
          view={view}
          onSave={save}
          onRemove={() => discard(target)}
          onClose={onClose}
        />
      )
    case 'NewZone':
      return <ZoneEditor view={view} onSave={save} onClose={onClose} />
    case 'DNSZone':
      return (
        <ZoneEditor
          view={view}
          original={target}
          onClose={onClose}
          onSave={save}
          onRemove={() => discard(target)}
          related={related(
            view.routes.filter((route) => route.zoneId === target.id),
            true,
          )}
        />
      )
    case 'Application':
      return (
        <AppEditor
          original={target}
          onSave={save}
          onClose={onClose}
          related={related(view.routes.filter((route) => route.appId === target.id))}
          addRoute={() => onOpen({ kind: 'NewRoute', appId: target.id })}
        />
      )
    case 'IngressEndpoint':
    case 'LoadBalancer':
      return (
        <EndpointEditor
          view={view}
          original={target}
          onSave={save}
          onClose={onClose}
          related={related(
            view.routes.filter((route) => {
              const path = view.resolve(route)
              return target.kind === 'IngressEndpoint'
                ? path.nodes.some((node) => node.id === target.id)
                : path.gateway?.id === target.id
            }),
          )}
        />
      )
    case 'Group':
      return (
        <Dialog
          title={
            <>
              <ArrowLeftRight size={18} />
              {target.routes[0] && distributions[target.routes[0].distribution]}
            </>
          }
          footer={<Button onClick={onClose}>Done</Button>}
          className="netDialog"
          onClose={onClose}
        >
          <p className="small">Choose a hostname to edit its routing policy.</p>
          {related(target.routes)}
        </Dialog>
      )
  }
}
