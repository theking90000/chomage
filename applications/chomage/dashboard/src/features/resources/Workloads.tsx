import { Box, Layers } from 'lucide-react'
import { Link } from 'react-router'
import { useData, type App, type Pod } from '@/data'
import { Empty, Item, Logo, Panel, Status } from '@/ui'
import { usePage } from './filters'
import { appPath, nodePath } from './navigation'
import { type AppView, type NodeView } from './model'

function Containers({ view }: { view: AppView }) {
  const { app, pods } = view
  const sidecars = app.sidecar?.split(', ').filter(Boolean) ?? []
  const sources = [app.id, ...sidecars]
  const running = pods.some((pod) => pod.ready)
  return (
    <Panel
      title="Containers per pod"
      action={
        <Link className="link" to={appPath(app.id, 'integrations')}>
          Integrations
        </Link>
      }
    >
      {app.actual ? (
        sources.map((source, i) => (
          <Item
            key={source}
            icon={i ? Layers : Box}
            title={source}
            subtitle={i ? 'Sidecar' : 'Main · v' + app.actual?.version}
            end={running ? <Status>Running</Status> : <Status tone="muted">Unconfirmed</Status>}
            to={appPath(app.id, 'logs') + '?source=' + encodeURIComponent(source)}
          />
        ))
      ) : (
        <Empty>No containers observed.</Empty>
      )}
    </Panel>
  )
}

function Placement({ pod, app, scope }: { pod: Pod; app?: App; scope: 'node' | 'app' }) {
  const destination =
    scope === 'app'
      ? nodePath(pod.node)
      : pod.app
        ? appPath(pod.app, 'workloads')
        : nodePath(pod.node, 'logs') + '?source=kubelet'
  return (
    <Item
      leading={app ? <Logo app={app} /> : undefined}
      icon={Box}
      title={pod.name}
      subtitle={(app?.category ?? pod.app ?? 'System') + ' · ' + pod.node}
      end={pod.ready ? <Status>Ready</Status> : <Status tone="orange">Not ready</Status>}
      to={destination}
    />
  )
}

export function Workloads({ view }: { view: AppView | NodeView }) {
  const { apps } = useData()
  const byApp = new Map(apps.map((app) => [app.id, app]))
  const { visible, pagination } = usePage(view.pods, 40)
  const logPath = 'app' in view ? appPath(view.app.id, 'logs') : nodePath(view.node.id, 'logs')
  return (
    <div className="stack">
      {'app' in view && <Containers view={view} />}
      <Panel
        title={
          <>
            Pods <span className="count">{view.pods.length}</span>
          </>
        }
        action={
          <Link className="link" to={logPath}>
            View logs
          </Link>
        }
      >
        {!visible.length ? (
          <Empty>
            {'app' in view && !view.app.actual ? 'Pod observations unavailable.' : 'No pods observed.'}
          </Empty>
        ) : (
          visible.map((pod) => (
            <Placement
              key={pod.node + '/' + pod.name}
              pod={pod}
              app={pod.app ? byApp.get(pod.app) : undefined}
              scope={'app' in view ? 'app' : 'node'}
            />
          ))
        )}
      </Panel>
      {pagination}
    </div>
  )
}
