import { useState } from 'react'
import { Link, Navigate, useNavigate, useParams } from 'react-router'
import { GitCompare, LayoutGrid, Trash2 } from 'lucide-react'
import { useData, type Template } from '@/data'
import { Confirm, Empty, IconButton, Logo } from '@/ui'
import { Form } from './Form'
import { Plan } from './Plan'
import { useSetups } from './context'
import { proposed, start, type Setup } from './setup'

function SetupEditor({ template }: { template: Template }) {
  const data = useData()
  const { drafts, save } = useSetups()
  const [discard, setDiscard] = useState(false)
  const navigate = useNavigate()
  const id = template.id
  const existing = data.snapshot.desired.find(
    (r) => r.kind === 'Application' && r.installation?.templateId === id,
  )
  if (existing) return <Navigate to={'/applications/' + existing.id + '/overview'} replace />
  const previous = data.resources
    .filter((r) => r.kind === 'Application')
    .find((r) => r.installation?.templateId === id)
  const setup = drafts.get(id) ?? start(template, data.resources, data.snapshot, previous)
  const app = previous ?? proposed(template, setup)
  const routes = setup.gateway ? setup.routes : []
  function clear() {
    if (previous) data.discard(previous)
    save(id)
  }
  function update(patch: Partial<Setup>) {
    if (!data.canEdit) return
    if (previous) data.discard(previous)
    const next = { ...setup, ...patch }
    if (patch.name !== undefined) {
      next.routes = setup.routes.map((route, i) => {
        const zone = data.resources.find((r) => r.kind === 'DNSZone' && r.id === route.zoneId)
        const suffix = zone?.kind === 'DNSZone' ? '.' + zone.domain : ''
        const key = next.name + (i ? '-' + (i + 1) : '')
        const host = route.hostname === route.id + suffix ? key + suffix : route.hostname
        return { ...route, id: key, appId: next.name, hostname: host }
      })
    }
    save(id, next)
  }
  function stage() {
    if (!previous) {
      data.stage(app, ...routes)
      save(id)
    }
    data.review()
  }
  return (
    <>
      <div className="spread setupTitle">
        <div className="row">
          <Logo app={template} />
          <div>
            <h1>Set up {template.name}</h1>
            <small>
              {data.snapshot.cluster.id} ·{' '}
              {previous && data.submitted
                ? 'Submitted'
                : previous
                  ? 'In review'
                  : drafts.has(id)
                    ? 'Draft saved in this tab'
                    : 'New application'}
            </small>
          </div>
        </div>
        <div className="row">
          <Link className="btn desktop" to="/applications/add">
            <LayoutGrid size={16} />
            Catalog
          </Link>
          <IconButton
            icon={Trash2}
            className="btn square"
            label="Discard setup"
            disabled={!data.canEdit}
            onClick={() => setDiscard(true)}
          />
        </div>
      </div>
      <div className="planShortcut">
        <button className="link" onClick={() => document.getElementById('setupPlan')?.focus()}>
          <GitCompare size={16} />
          View deployment plan
        </button>
      </div>
      <div className="setupLayout">
        <Form template={template} setup={setup} app={app} update={update} />
        <Plan app={app} routes={routes} previous={previous} onStage={stage} />
      </div>
      {discard && (
        <Confirm
          title={'Discard ' + template.name + ' setup?'}
          action="Discard"
          onClose={() => setDiscard(false)}
          onConfirm={() => {
            clear()
            navigate('/applications/add')
          }}
        >
          <p>Remove the unfinished application and its new routes from this tab?</p>
        </Confirm>
      )}
    </>
  )
}

export default function SetupPage() {
  const { templateId } = useParams()
  const { snapshot } = useData()
  const template = snapshot.templates.find((t) => t.id === templateId)
  return template ? (
    <SetupEditor key={template.id} template={template} />
  ) : (
    <Empty>
      Application template unavailable.
      <Link className="link" to="/applications/add">
        Browse catalog
      </Link>
    </Empty>
  )
}
