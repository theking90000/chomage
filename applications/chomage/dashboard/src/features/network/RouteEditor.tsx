import { useState } from 'react'
import { Link } from 'react-router'
import { Globe, Network } from 'lucide-react'
import { useData } from '@/data'
import { Field } from '@/ui'
import { EditorFrame } from './EditorFrame'
import { RouteFields } from './RouteFields'
import type { HTTPRoute } from './model'
import { hasGatewayProvider, newRoute, type NetworkView } from './routing'

interface RouteEditorProps {
  initial: HTTPRoute
  editing: boolean
  view: NetworkView
  onSave: (route: HTTPRoute) => void
  onRemove?: () => void
  onClose: () => void
  lockApp?: boolean
  setup?: boolean
}

export function RouteEditor({
  initial,
  editing,
  view,
  onSave,
  onRemove,
  onClose,
  lockApp,
  setup,
}: RouteEditorProps) {
  const { resources, snapshot } = useData()
  const [route, setRoute] = useState(initial)
  const path = view.resolve(route, setup)
  const options = view.applications.filter((app) => app.installation?.access !== 'Internal')
  const duplicate = !editing && view.routes.some((item) => item.id === route.id)
  const error = !hasGatewayProvider(snapshot)
    ? 'No gateway provider is available.'
    : duplicate
      ? 'This route name is already in use.'
      : path.error

  function selectApp(appId: string) {
    if (editing) return setRoute({ ...route, appId })
    const { id, hostname } = newRoute(appId, resources, route.zoneId)
    setRoute({ ...route, id, appId, hostname })
  }
  return (
    <EditorFrame
      title={
        <>
          <Network size={18} />
          {editing ? 'Edit' : 'Add'} route
        </>
      }
      action={setup ? 'Save route' : undefined}
      onSave={() => onSave(route)}
      error={error}
      onClose={onClose}
      remove={onRemove ? { name: initial.hostname, onConfirm: onRemove } : undefined}
    >
      {!setup && (
        <Field label="Application">
          <select
            value={route.appId}
            disabled={lockApp}
            onChange={(event) => selectApp(event.currentTarget.value)}
          >
            {!path.app && (
              <option value={route.appId} disabled>
                {route.appId || 'Select an application'}
              </option>
            )}
            {options.map((app) => (
              <option key={app.id} value={app.id}>
                {app.id}
              </option>
            ))}
          </select>
        </Field>
      )}
      <RouteFields
        view={view}
        path={path}
        onChange={setRoute}
        action={
          !setup && (
            <Link className="link" to="/network/zones" onClick={onClose}>
              <Globe size={16} />
              Manage zones
            </Link>
          )
        }
      />
    </EditorFrame>
  )
}
