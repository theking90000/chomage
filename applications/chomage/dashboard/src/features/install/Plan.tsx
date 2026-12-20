import {
  Activity,
  Boxes,
  Database,
  GitBranch,
  GitCompare,
  Globe,
  HardDrive,
  Layers,
  Network,
  ShieldCheck,
  type LucideIcon,
} from 'lucide-react'
import { useData, type Application, type Resource, type Snapshot } from '@/data'
import { Button, Status } from '@/ui'
import { plannedSidecars } from '@/features/resources/integrations'
import { validImageTag } from '@/features/resources/deployment'
import { distributions, type HTTPRoute } from '@/features/network/model'
import { resolveRoute, validateNetwork } from '@/features/network/routing'

function problem(app: Application, snapshot: Snapshot, others: Resource[]) {
  const spec = app.installation
  if (!spec) return 'Missing installation settings.'
  if (!/^[a-z](?:[a-z0-9-]{0,46}[a-z0-9])?$/.test(app.id) || app.id === 'add')
    return 'Choose a lowercase name starting with a letter, up to 48 characters, with hyphens only inside. “add” is reserved.'
  if (
    snapshot.apps.some((a) => a.id === app.id) ||
    others.some((r) => r.kind === 'Application' && r.id === app.id)
  )
    return 'An application already uses this name.'
  if (!/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(spec.namespace))
    return 'Enter a valid Kubernetes namespace.'
  if (!validImageTag(app.version)) return 'Use a valid container image tag of up to 48 characters.'
  if (!Number.isInteger(spec.sizeGiB) || spec.sizeGiB < 1 || spec.sizeGiB > 4096)
    return 'Choose a whole number from 1 to 4096 GiB.'
  if (
    spec.database &&
    !snapshot.apps.some((a) => a.name === spec.database && a.actual?.phase === 'ready')
  )
    return spec.database + ' is required and unavailable.'
  for (const dependency of ['sso', 'metrics', 'backups'] as const) {
    if (app[dependency] && !snapshot.providers.some((p) => p.type === dependency))
      return 'No provider for ' + dependency + '. Disable it or connect a provider.'
  }
  if (app.sso && !snapshot.groups.some((group) => group.name === spec.group))
    return 'Choose an available identity group.'
}

function Row({ icon: Icon, label, value }: { icon: LucideIcon; label: string; value: string }) {
  return (
    <div className="planLine">
      <Icon size={16} />
      <div>
        <small>{label}</small>
        {value}
      </div>
    </div>
  )
}

interface Props {
  app: Application
  routes: HTTPRoute[]
  previous?: Application
  onStage: () => void
}
export function Plan({ app, routes, previous, onStage }: Props) {
  const { snapshot, resources, canEdit, count, previewPath, submitted, review } = useData()
  const config = app.installation
  if (!config) return null
  const others = previous
    ? resources.filter((r) => r !== previous && !(r.kind === 'HTTPRoute' && r.appId === previous.id))
    : resources
  const projected = [...others, app, ...routes]
  const issue =
    problem(app, snapshot, others) ??
    (config && app.sso && !routes.length
      ? 'Restore the gateway route or disable single sign-on.'
      : validateNetwork(projected, snapshot)[0])
  const sidecars = plannedSidecars(app)
  const providerName = (type: Snapshot['providers'][number]['type']) =>
    snapshot.providers.find((p) => p.type === type)?.name ?? 'Unavailable'
  return (
    <section className="panel plan" id="setupPlan" tabIndex={-1}>
      <div className="spread">
        <h2>Deployment plan</h2>
        <span className="count">
          {routes.length + 1} file{routes.length ? 's' : ''}
        </span>
      </div>
      <div className="planBody">
        <Row icon={Boxes} label="Workload" value={config.namespace + ' / ' + app.id} />
        <Row
          icon={HardDrive}
          label="Storage"
          value={
            config.sizeGiB + ' GiB · ' + config.storageClass + (app.backups ? ' · Daily backups' : '')
          }
        />
        {!routes.length && <Row icon={Globe} label="Endpoint" value="Cluster only" />}
        {routes.map((r, index) => {
          const path = resolveRoute(r, projected, snapshot.pods, true)
          return (
            <div key={r.id}>
              <Row
                icon={Globe}
                label={index ? distributions[r.distribution] : 'Endpoint'}
                value={'https://' + r.hostname}
              />
              {!index && (
                <Row
                  icon={Network}
                  label={distributions[r.distribution]}
                  value={path.nodes.map((n) => n.id).join(' · ') || 'No ingress nodes'}
                />
              )}
            </div>
          )
        })}
        {routes.length > 0 && (
          <Row
            icon={ShieldCheck}
            label="Access"
            value={app.sso ? providerName('sso') + ' · ' + config.group : 'App authentication'}
          />
        )}
        {config.database && (
          <Row icon={Database} label="Database" value={config.database + ' · ' + app.id} />
        )}
        <Row
          icon={Activity}
          label="Metrics"
          value={app.metrics ? providerName('metrics') : 'Disabled'}
        />
        {!!sidecars.length && <Row icon={Layers} label="Sidecars" value={sidecars.join(', ')} />}
      </div>
      <div className="planEnd">
        {[app, ...routes].map((r) => (
          <div className="planFile" key={r.kind + r.id}>
            <GitBranch size={16} />
            <code>{previewPath(r)}</code>
          </div>
        ))}
        {submitted && previous ? (
          <Status>Submitted · Awaiting refresh</Status>
        ) : issue ? (
          <div className="error" role="alert">
            {issue}
          </div>
        ) : (
          <Status>{canEdit ? 'Ready for review' : 'Read-only'}</Status>
        )}
        {!submitted && count > (previous ? routes.length + 1 : 0) && (
          <small>Includes your other pending changes.</small>
        )}
        <Button
          variant="primary"
          icon={GitCompare}
          disabled={!submitted && (Boolean(issue) || !canEdit)}
          onClick={submitted ? review : onStage}
        >
          {submitted ? 'View submission' : 'Review changes'}
        </Button>
        <small>Demo only. No deployment will run.</small>
      </div>
    </section>
  )
}
