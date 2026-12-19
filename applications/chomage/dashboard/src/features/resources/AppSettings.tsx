import { HardDrive } from 'lucide-react'
import { Link } from 'react-router'
import { useData } from '@/data'
import { Empty, Item, Panel } from '@/ui'
import { AppRoutes } from '@/features/network/ResourceRoutes'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Choice, ImageVersion, Replicas, Toggle } from './SettingsControls'
import type { AppView } from './model'

export function Preferences({ view, title }: { view: AppView; title: string }) {
  const { stage } = useData()
  const {
    effective,
    base,
    app: { settings },
  } = view
  if (!effective || !base || !settings) return null
  return (
    <Panel title={title}>
      <Choice
        label={settings.policy.label}
        hint={settings.policy.hint}
        options={settings.policy.opts}
        value={effective.policy}
        modified={base.policy !== effective.policy}
        onChange={(policy) => stage({ ...effective, policy })}
      />
      <Toggle
        label={settings.feature.label}
        hint={settings.feature.hint}
        checked={effective.feature}
        modified={base.feature !== effective.feature}
        onChange={(feature) => stage({ ...effective, feature })}
      />
    </Panel>
  )
}

export function SetupLink({ templateId }: { templateId: string }) {
  return (
    <Link className="link" to={'/applications/add/' + encodeURIComponent(templateId)}>
      Edit setup
    </Link>
  )
}

function EditUnavailable({ view }: { view: AppView }) {
  const setup = view.effective?.installation
  return (
    <Empty>
      {setup ? (
        <>
          This installation is staged. <SetupLink templateId={setup.templateId} />
        </>
      ) : (
        'No editable application configuration is available.'
      )}
    </Empty>
  )
}

export function AppSettings({ view }: { view: AppView }) {
  const { stage } = useData()
  const { app, effective, base } = view
  if (!effective || !base) return <EditUnavailable view={view} />
  const storage = effective.installation

  return (
    <div className="stack config">
      <Preferences view={view} title={app.name + ' preferences'} />
      <Panel title="Deployment">
        <Replicas
          count={effective.replicas}
          hint={
            base.replicas !== effective.replicas
              ? 'Declared ' +
                base.replicas +
                ' · ' +
                (app.actual ? view.ready + ' ready' : 'Runtime unavailable')
              : 'Desired number of pods.'
          }
          modified={base.replicas !== effective.replicas}
          onChange={(replicas) => stage({ ...effective, replicas })}
        />
        <ImageVersion
          value={effective.version}
          hint={
            base.version !== effective.version
              ? 'Declared v' +
                base.version +
                ' · ' +
                (app.actual ? 'Running v' + app.actual.version : 'Runtime unavailable')
              : 'Container tag for the next rollout.'
          }
          modified={base.version !== effective.version}
          onChange={(version) => stage({ ...effective, version })}
        />
      </Panel>
      {storage && (
        <Panel title="Storage">
          <Item
            title={storage.sizeGiB + ' GiB · ' + storage.storageClass}
            subtitle="Persistent volume"
            icon={HardDrive}
          />
        </Panel>
      )}
      <ReviewStrip />
    </div>
  )
}

function Services({ view }: { view: AppView }) {
  const { stage, snapshot } = useData()
  const { base, effective } = view
  if (!base || !effective) return null
  const installation = effective.installation
  const services = snapshot.providers.filter(
    (service) =>
      service.type !== 'routes' && (service.type !== 'sso' || installation?.access !== 'Internal'),
  )
  if (!services.length) return null

  return (
    <Panel title="Connected services">
      {services.map(
        ({ type, description, name }) =>
          type !== 'routes' && (
            <Toggle
              key={type}
              label={description}
              hint={name}
              checked={effective[type]}
              modified={base[type] !== effective[type]}
              onChange={(enabled) => stage({ ...effective, [type]: enabled })}
            />
          ),
      )}
      {installation && effective.backups && installation.retentionDays !== undefined && (
        <Choice
          label="Snapshot retention"
          value={installation.retentionDays + ' days'}
          options={['7 days', '14 days', '30 days', '90 days']}
          modified={base.installation?.retentionDays !== installation.retentionDays}
          onChange={(value) =>
            stage({
              ...effective,
              installation: { ...installation, retentionDays: parseInt(value, 10) },
            })
          }
        />
      )}
      {installation && effective.sso && installation.group && (
        <Choice
          label="Allowed group"
          value={installation.group}
          options={snapshot.groups.map((group) => group.name)}
          modified={base.installation?.group !== installation.group}
          onChange={(group) => stage({ ...effective, installation: { ...installation, group } })}
        />
      )}
    </Panel>
  )
}

export function AppIntegrations({ view }: { view: AppView }) {
  const { stage } = useData()
  const { app, effective, base } = view
  if (!effective) return <EditUnavailable view={view} />

  return (
    <div className="stack config">
      {effective.installation?.access !== 'Internal' && <AppRoutes appId={app.id} />}
      {base ? <Services view={view} /> : <EditUnavailable view={view} />}
      {base && app.sidecar && (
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
