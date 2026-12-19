import { Layers } from 'lucide-react'
import { useData, type Application } from '@/data'
import { proposed, start } from '@/features/install/setup'
import { AppRoutes } from '@/features/network/ResourceRoutes'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Empty, Item, Panel } from '@/ui'
import { EditUnavailable } from './AppSettings'
import { Choice, Toggle } from './SettingsControls'
import { plannedSidecars } from './integrations'
import type { AppView } from './model'

function Services({ app, base, ingress }: { app: Application; base: Application; ingress: boolean }) {
  const { stage, resources, snapshot } = useData()
  const installation = app.installation
  const template = snapshot.templates.find((item) => item.id === installation?.templateId)
  const groups = snapshot.groups.map((group) => group.name)
  const services = snapshot.providers.filter(
    (service) =>
      service.type !== 'routes' && (service.type !== 'sso' || installation?.access !== 'Internal'),
  )
  if (!services.length) return <Empty>No connected services available.</Empty>

  function unavailable(type: 'metrics' | 'backups' | 'sso') {
    if (!installation) return
    if (!template) return 'Application template is unavailable.'
    if (type !== 'sso' || app.sso) return
    if (!ingress) return 'Add an ingress route to enable single sign-on.'
    if (!groups.length) return 'No identity groups available.'
  }

  function toggle(type: 'metrics' | 'backups' | 'sso', enabled: boolean) {
    const next = { ...app, [type]: enabled }
    if (!template || !installation) return stage(next)

    // Preserve other edits, including overrides, when deriving the dependent setup fields.
    const setup = start(template, resources, snapshot, next)
    const previous = base.installation
    const plan = proposed(template, {
      ...setup,
      gateway: ingress || next.sso,
      retention: installation.retentionDays ?? previous?.retentionDays ?? setup.retention,
      group: installation.group ?? previous?.group ?? setup.group,
    })
    if (!plan.installation) return
    const { retentionDays, group, exporter } = plan.installation
    stage({
      ...next,
      sidecar: plan.sidecar,
      installation: { ...installation, retentionDays, group, exporter },
    })
  }

  return (
    <Panel title="Connected services">
      {services.map(({ type, description, name }) => {
        if (type === 'routes') return null
        const reason = unavailable(type)
        return (
          <Toggle
            key={type}
            label={description}
            hint={reason ?? name}
            checked={app[type]}
            disabled={!!reason}
            modified={base[type] !== app[type]}
            onChange={(enabled) => toggle(type, enabled)}
          />
        )
      })}
      {installation && app.backups && installation.retentionDays !== undefined && (
        <Choice
          label="Snapshot retention"
          value={installation.retentionDays + ' days'}
          options={['7 days', '14 days', '30 days', '90 days']}
          modified={base.installation?.retentionDays !== installation.retentionDays}
          onChange={(value) =>
            stage({
              ...app,
              installation: { ...installation, retentionDays: parseInt(value, 10) },
            })
          }
        />
      )}
      {installation && app.sso && installation.group && (
        <Choice
          label="Allowed group"
          value={installation.group}
          options={groups}
          modified={base.installation?.group !== installation.group}
          onChange={(group) => stage({ ...app, installation: { ...installation, group } })}
        />
      )}
    </Panel>
  )
}

export function AppIntegrations({ view }: { view: AppView }) {
  const { stage } = useData()
  const { app, effective, base } = view
  if (!effective) return <EditUnavailable view={view} />
  const sidecars = plannedSidecars(effective)
  return (
    <div className="stack config">
      {effective.installation?.access !== 'Internal' && <AppRoutes appId={app.id} />}
      {base ? (
        <Services app={effective} base={base} ingress={view.ingress} />
      ) : (
        <EditUnavailable view={view} />
      )}
      {sidecars.length > 0 && (
        <Panel title="Sidecars">
          {sidecars.map((name) => (
            <Item key={name} icon={Layers} title={name} subtitle="Configured by connected services." />
          ))}
        </Panel>
      )}
      {base && app.sidecar && !effective.installation && (
        <Panel title="Sidecars">
          <Toggle
            label={app.sidecar}
            hint="Run the companion container alongside each replica."
            checked={effective.sidecar}
            modified={base.sidecar !== effective.sidecar}
            onChange={(sidecar) => stage({ ...effective, sidecar })}
          />
        </Panel>
      )}
      <ReviewStrip />
    </div>
  )
}
