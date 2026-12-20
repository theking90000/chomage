import { Box, ChevronRight } from 'lucide-react'
import { Link } from 'react-router'
import { useData, type App } from '@/data'
import { Empty, Logo } from '@/ui'
import { AppStatus, DraftMark } from './Identity'
import { IntegrationIcons } from './IntegrationIcons'
import { connections } from './integrations'
import { appPath } from './navigation'
import { applicationViews, appStatus, readyCount, type AppView } from './model'
import { Sort } from './Sort'

export function AppRows({ apps }: { apps: App[] }) {
  const data = useData()
  return apps.length ? (
    <AppTable views={applicationViews(data, apps)} />
  ) : (
    <Empty>No applications.</Empty>
  )
}

export function AppTable({ views, sortable = false }: { views: AppView[]; sortable?: boolean }) {
  const { snapshot } = useData()
  return (
    <>
      <div className="appgrid labels">
        <span>{sortable ? <Sort by="name">Name</Sort> : 'Name'}</span>
        <span>{sortable ? <Sort by="status">Status</Sort> : 'Status'}</span>
        <span>{sortable ? <Sort by="pods">Pods</Sort> : 'Pods'}</span>
        <span className="itgs">Integrations</span>
      </div>
      {views.map((view) => (
        <Link to={appPath(view.app.id)} key={view.app.id} className="appgrid">
          <span className="row name">
            <Logo app={view.app} />
            <span className="cut" title={view.app.name}>
              {view.app.name}
            </span>
            {view.modified && view.base && <DraftMark />}
          </span>
          <AppStatus view={view} />
          <span>{readyCount(view)}</span>
          <IntegrationIcons items={connections(snapshot.providers, view.effective, view.ingress)} />
          <ChevronRight className="dim" size={15} />
        </Link>
      ))}
    </>
  )
}

export function AppCard({ view }: { view: AppView }) {
  const { snapshot } = useData()
  const { app, modified } = view
  const items = connections(snapshot.providers, view.effective, view.ingress)
  const stats = app.stats.length
    ? app.stats.slice(0, 2)
    : [
        { label: 'Version', value: app.actual?.version ?? '—' },
        { label: 'Integrations', value: view.effective ? items.length : '—' },
      ]
  return (
    <Link to={appPath(app.id)} className="panel tile stack entry">
      <div className="spread">
        <div className="row grow">
          <Logo app={app} />
          <div className="grow">
            <h3 className="cut" title={app.name}>
              {app.name}
            </h3>
            <small>{app.category}</small>
          </div>
        </div>
        {modified && appStatus(view) === 'Healthy' ? <DraftMark /> : <AppStatus view={view} />}
      </div>
      <div className="statPair">
        {stats.map(({ label, value }) => (
          <div key={label}>
            <strong>{value}</strong>
            <small>{label}</small>
          </div>
        ))}
      </div>
      <div className="spread tileFoot">
        <div className="row">
          <Box size={15} />
          {readyCount(view)} pods
        </div>
        <IntegrationIcons items={items} />
      </div>
    </Link>
  )
}
