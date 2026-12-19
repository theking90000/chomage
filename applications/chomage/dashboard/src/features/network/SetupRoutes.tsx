import { useState } from 'react'
import { ChevronRight, Globe, Plus } from 'lucide-react'
import { useData, type Application } from '@/data'
import { RouteFields } from './RouteFields'
import { ZoneEditor } from './ZoneEditor'
import { RouteEditor } from './RouteEditor'
import { distributions, targetLabels, type DNSZone, type HTTPRoute } from './model'
import { networkView, newRoute, moveRoute } from './routing'
import './network.css'

interface SetupRoutesProps {
  routes: HTTPRoute[]
  onChange: (routes: HTTPRoute[]) => void
  app: Application
}

// Setup owns unfinished routes. Only new zones join the shared draft immediately.
export function SetupRoutes({ app, routes, onChange }: SetupRoutesProps) {
  const { resources, snapshot, stage, canEdit, notify } = useData()
  const [dialog, setDialog] = useState<'zone' | HTTPRoute>()
  const [first, ...rest] = routes
  if (!first) return null
  const projected = resources.filter(
    (item) =>
      !(item.kind === 'Application' && item.id === app.id) &&
      !(item.kind === 'HTTPRoute' && item.appId === app.id),
  )
  projected.push(app, ...routes)
  const view = networkView(projected, snapshot.pods)
  const path = view.resolve(first, true)
  const close = () => setDialog(undefined)
  const addZone = (zone: DNSZone) => {
    stage(zone)
    onChange([moveRoute(first, zone, view), ...rest])
    notify('DNS zone staged')
    close()
  }
  const save = (extra: HTTPRoute) => {
    const next = rest.some((item) => item.id === extra.id)
      ? rest.map((item) => (item.id === extra.id ? extra : item))
      : [...rest, extra]
    onChange([first, ...next])
    close()
  }
  const editing = dialog && dialog !== 'zone' && rest.some((item) => item.id === dialog.id)

  return (
    <>
      <RouteFields
        view={view}
        path={path}
        onChange={(route) => onChange([route, ...rest])}
        action={
          <button type="button" className="link" disabled={!canEdit} onClick={() => setDialog('zone')}>
            <Globe size={16} />
            Add DNS zone
          </button>
        }
      />
      <div className="moreDomains">
        <div className="spread">
          <strong>Additional domains</strong>
          <button
            type="button"
            className="link"
            disabled={!canEdit || !view.zones.length}
            onClick={() => setDialog(newRoute(first.appId, projected, first.zoneId))}
          >
            <Plus size={16} />
            Add route
          </button>
        </div>
        {rest.map((item) => {
          const error = view.resolve(item, true).error
          return (
            <button type="button" key={item.id} className="extraRow" onClick={() => setDialog(item)}>
              <Globe size={16} />
              <span>
                {item.hostname}
                <small>
                  {distributions[item.distribution]} · {targetLabels[item.targets]}
                </small>
                {error && <small className="warn">{error}</small>}
              </span>
              <ChevronRight size={16} />
            </button>
          )
        })}
      </div>
      {dialog === 'zone' ? (
        <ZoneEditor view={view} onSave={addZone} onClose={close} />
      ) : (
        dialog && (
          <RouteEditor
            initial={dialog}
            editing={!!editing}
            view={view}
            onSave={save}
            setup
            onRemove={
              editing
                ? () => {
                    onChange(routes.filter((item) => item.id !== dialog.id))
                    close()
                  }
                : undefined
            }
            onClose={close}
          />
        )
      )}
    </>
  )
}
