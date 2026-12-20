import { Activity, Box, Boxes, CircleCheck, GitBranch, Plug } from 'lucide-react'
import { Link } from 'react-router'
import { useData } from '@/data'
import { Item, Panel, Status } from '@/ui'
import { Metrics } from '@/features/metrics'
import { RecordRows } from './Records'
import { recordIcon } from './recordIcons'
import { DraftMark } from './Identity'
import { connections } from './integrations'
import { appPath, recordTab } from './navigation'
import { differsFromGit, readyCount, type AppView } from './model'

function DeploymentStatus({ view }: { view: AppView }) {
  const phase = view.app.actual?.phase
  if (!phase) return <Status tone="muted">Unobserved</Status>
  if (phase === 'failed') return <Status tone="pink">Failed</Status>
  if (phase === 'pending') return <Status tone="orange">Pending</Status>
  return <Status>Ready</Status>
}

function Deployment({ view, providers }: { view: AppView; providers: string[] }) {
  const { snapshot, review, history } = useData()
  const { app, modified } = view
  const sidecar = app.actual && app.sidecar
  const revision = app.actual?.revision
  const applied =
    view.base &&
    revision === snapshot.revision &&
    app.actual?.phase === 'ready' &&
    !differsFromGit(view)
  let description = revision ? 'Runtime revision · ' + revision : 'No applied revision'
  if (applied) description = 'Applied revision'
  if (modified) description = view.submitted ? 'Awaiting observation' : 'Changes in review'
  return (
    <Panel
      title="Deployment"
      action={
        <Link className="link" to={appPath(app.id, 'settings')}>
          Settings
        </Link>
      }
    >
      <Item
        icon={Box}
        title="Workloads"
        subtitle={
          sidecar ? sidecar + ' sidecar' : app.actual ? 'Main container only' : 'No runtime reported'
        }
        end={<DeploymentStatus view={view} />}
        to={appPath(app.id, 'workloads')}
      />
      <Item
        icon={Plug}
        title="Configured integrations"
        subtitle={view.effective ? providers.join(' · ') || 'None configured' : 'No declaration'}
        to={appPath(app.id, 'integrations')}
      />
      <Item
        icon={GitBranch}
        title={snapshot.branch + ' · ' + snapshot.revision}
        subtitle={description}
        end={
          modified ? <DraftMark /> : applied ? <CircleCheck size={17} className="good" /> : undefined
        }
        onClick={modified ? review : () => history('Application/' + app.id)}
      />
    </Panel>
  )
}

export function AppOverview({ view }: { view: AppView }) {
  const { snapshot } = useData()
  const { app, base, effective } = view
  const tab = app.businessTab
  const path = tab && appPath(app.id, recordTab(tab))
  const providers = connections(snapshot.providers, effective, view.ingress)
  const Icon = recordIcon(app.businessIcon)
  const stats = app.stats.slice(0, 2)

  return (
    <>
      <div className={'bizStats panel' + (stats.length ? '' : ' minimalStats')}>
        {stats.map(({ label, value }, index) => {
          const StatIcon = index === 0 ? Icon : Activity
          const content = (
            <>
              <small className="row">
                <StatIcon size={16} />
                {label}
              </small>
              <strong>{value}</strong>
            </>
          )
          return path ? (
            <Link key={label} to={path}>
              {content}
            </Link>
          ) : (
            <div key={label}>{content}</div>
          )
        })}
        <Link to={appPath(app.id, 'workloads')}>
          <small className="row">
            <Boxes size={16} />
            Ready pods
          </small>
          <strong>{readyCount(view, ' / ')}</strong>
        </Link>
        <Link to={appPath(app.id, 'integrations')}>
          <small className="row">
            <Plug size={16} />
            Integrations
          </small>
          <strong>{effective ? providers.length : '—'}</strong>
        </Link>
      </div>

      {base?.metrics === false && (
        <div className="pending spread wrap">
          Metric collection is disabled in Git.
          <Link className="link" to={appPath(app.id, 'integrations')}>
            Manage integrations
          </Link>
        </div>
      )}
      {snapshot.metrics['app:' + app.id]?.length || (app.actual && base?.metrics !== false) ? (
        <Metrics title="Performance" scope={'app:' + app.id} />
      ) : null}

      <div className={path ? 'columns' : 'standaloneDeployment'}>
        {path && (
          <Panel
            title={tab}
            action={
              <Link className="link" to={path}>
                View all
              </Link>
            }
          >
            <RecordRows rows={app.records.slice(0, 3)} view={view} />
          </Panel>
        )}
        <Deployment view={view} providers={providers.map((provider) => provider.name)} />
      </div>
    </>
  )
}
