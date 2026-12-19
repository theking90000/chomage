import { Link, useParams } from 'react-router'
import { useData } from '@/data'
import { Logo } from '@/ui'
import { AppOverview } from './AppOverview'
import { AppIntegrations } from './AppIntegrations'
import { AppSettings, SetupLink } from './AppSettings'
import { AppStatus } from './Identity'
import { Logs } from './Logs'
import { Records } from './Records'
import { MissingResource, Workspace } from './Workspace'
import { Workloads } from './Workloads'
import { appPath } from './navigation'
import { applicationViews, differsFromGit, readyCount, type AppView } from './model'

function ApplicationNotices({ view, tab }: { view: AppView; tab: string }) {
  const { app, base, effective, ready } = view
  const { actual, health } = app
  if (!base && effective?.installation) {
    if (view.submitted) return null
    return (
      <div className="banner info">
        Staged installation. Deployment has not been observed.
        <SetupLink templateId={effective.installation.templateId} />
      </div>
    )
  }
  const drift = base && actual?.phase === 'ready' && differsFromGit(view)
  return (
    <>
      {!base && (
        <div className="banner">Running without a matching declaration in the current revision.</div>
      )}
      {base && !actual && (
        <div className="banner info">
          {base.installation
            ? 'Installation declared. Waiting for the first deployment observation.'
            : 'Declared in Git. No deployment observed yet.'}
        </div>
      )}
      {actual?.phase === 'pending' && (
        <div className="banner info">
          Deployment is still reconciling.{' '}
          {tab !== 'workloads' && (
            <Link className="link" to={appPath(app.id, 'workloads')}>
              View workloads
            </Link>
          )}
        </div>
      )}
      {actual?.phase === 'failed' && (
        <div className="banner error">
          Reconciliation failed.{' '}
          {tab !== 'logs' && (
            <Link className="link" to={appPath(app.id, 'logs')}>
              Inspect logs
            </Link>
          )}
        </div>
      )}
      {drift && (
        <div className="banner">
          Git requests {base.replicas} {base.replicas === 1 ? 'replica' : 'replicas'} at v{base.version}
          . Observed {ready} ready at v{actual.version}.
          {tab !== 'settings' && (
            <Link className="link" to={appPath(app.id, 'settings')}>
              Inspect settings
            </Link>
          )}
        </div>
      )}
      {actual && !health && <div className="banner">Application health observations unavailable.</div>}
      {health === 'degraded' && (
        <div className="banner error">
          Application probes report degraded health.{' '}
          {tab !== 'logs' && (
            <Link className="link" to={appPath(app.id, 'logs')}>
              Inspect logs
            </Link>
          )}
        </div>
      )}
    </>
  )
}

function Body({ view, tab }: { view: AppView; tab: string }) {
  switch (tab) {
    case 'overview':
      return <AppOverview view={view} />
    case 'settings':
      return <AppSettings view={view} />
    case 'integrations':
      return <AppIntegrations view={view} />
    case 'workloads':
      return <Workloads view={view} />
    case 'logs':
      return <Logs resource={{ title: view.app.name, entries: view.app.logs }} />
    default:
      return <Records view={view} />
  }
}

export function ApplicationPage() {
  const { id, tab = 'overview' } = useParams()
  const data = useData()
  const app = data.apps.find((item) => item.id === id)
  const view = app && applicationViews(data, [app])[0]
  if (!view || !app) return <MissingResource collection="applications" />

  const placements = [...new Set(view.pods.map((pod) => pod.node))].join(', ')
  return (
    <Workspace
      key={app.id}
      app={app}
      id={app.id}
      title={app.name}
      tab={tab}
      status={<AppStatus view={view} />}
      logo={<Logo app={app} />}
      modified={view.modified && !!view.base}
      meta={[
        app.category,
        app.actual ? 'v' + app.actual.version : '',
        readyCount(view, ' / ') + ' pods',
        placements,
      ]}
    >
      <ApplicationNotices view={view} tab={tab} />
      <Body view={view} tab={tab} />
    </Workspace>
  )
}
