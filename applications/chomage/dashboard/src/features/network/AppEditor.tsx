import { useState, type ReactNode } from 'react'
import { Link } from 'react-router'
import { Boxes, Plug, Plus } from 'lucide-react'
import { useData, type Application } from '@/data'
import { maxReplicas, maxTagLength, validImageTag } from '@/features/resources/deployment'
import { Field, Logo } from '@/ui'
import { hasGatewayProvider } from './routing'
import { EditorFrame } from './EditorFrame'

export function AppEditor({
  original,
  onSave,
  onClose,
  addRoute,
  related,
}: {
  original: Application
  onSave: (value: Application) => void
  onClose: () => void
  addRoute: () => void
  related: ReactNode
}) {
  const { apps, canEdit, snapshot, resources } = useData()
  const detail = apps.find((app) => app.id === original.id)
  const [version, setVersion] = useState(original.version)
  const [count, setCount] = useState(String(original.replicas))
  const replicas = Number(count)
  const valid =
    Number.isInteger(replicas) && replicas >= 1 && replicas <= maxReplicas && validImageTag(version)
  return (
    <EditorFrame
      title={
        <>
          {detail ? <Logo app={detail} /> : <Boxes size={18} />}
          {detail?.name ?? original.id}
        </>
      }
      error={valid ? undefined : 'Use a valid image tag and 1 to ' + maxReplicas + ' replicas.'}
      onSave={() => onSave({ ...original, replicas, version })}
      onClose={onClose}
      related={
        <>
          {related}
          <div className="spread">
            <Link
              className="link"
              to={'/applications/' + encodeURIComponent(original.id) + '/integrations'}
            >
              <Plug size={16} />
              App integrations
            </Link>
            {canEdit &&
              hasGatewayProvider(snapshot) &&
              original.installation?.access !== 'Internal' &&
              resources.some((r) => r.kind === 'DNSZone') && (
                <button className="link" type="button" onClick={addRoute}>
                  <Plus size={16} />
                  Add route
                </button>
              )}
          </div>
        </>
      }
    >
      <div className="inputPair">
        <Field label="Replicas">
          <input
            type="number"
            min={1}
            max={maxReplicas}
            value={count}
            onChange={(event) => setCount(event.currentTarget.value)}
          />
        </Field>
        <Field label="Image tag">
          <input
            maxLength={maxTagLength}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            value={version}
            onChange={(event) => setVersion(event.currentTarget.value)}
          />
        </Field>
      </div>
    </EditorFrame>
  )
}
