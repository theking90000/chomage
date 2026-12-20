import {
  Box,
  Cpu,
  Database,
  GitBranch,
  GitCommitHorizontal,
  LayoutGrid,
  Network,
  RefreshCw,
  Server,
  TriangleAlert,
  CircleCheck,
  type LucideIcon,
} from 'lucide-react'
import { Link } from 'react-router'
import { useData, type Activity } from '@/data'
import { Empty, Panel, SymbolIcon, type Tone } from '@/ui'
import { AppRows } from '@/features/resources/AppRows'
import { Metrics } from '@/features/metrics'

const markers: Record<Activity['type'], [LucideIcon, Tone]> = {
  sync: [RefreshCw, 'green'],
  revision: [GitCommitHorizontal, 'violet'],
  backup: [Database, 'blue'],
  warning: [TriangleAlert, 'orange'],
  pod: [Box, 'violet'],
  network: [Network, 'blue'],
  check: [CircleCheck, 'green'],
}

export function Timeline({ limit }: { limit?: number }) {
  const { snapshot, history } = useData()
  return snapshot.events.length ? (
    <div className="timeline">
      {snapshot.events.slice(0, limit).map(({ type, title, description, age, to }) => {
        const [icon, tone] = markers[type]
        const content = (
          <>
            <SymbolIcon icon={icon} tone={tone} />
            <span className="grow">
              {title}
              <small>{description}</small>
            </span>
            <time>{age}</time>
          </>
        )
        return to ? (
          <Link className="event" key={title} to={to}>
            {content}
          </Link>
        ) : (
          <button className="event" key={title} onClick={() => history()}>
            {content}
          </button>
        )
      })}
    </div>
  ) : (
    <Empty>No recent activity.</Empty>
  )
}

function Summary() {
  const { snapshot, history } = useData()
  const { cluster, nodes, pods, apps, branch, revision, repository } = snapshot
  const status = !nodes.length ? 'No nodes' : nodes.some((n) => !n.ready) ? 'Degraded' : 'Healthy'
  return (
    <section className="hero">
      <div className="row">
        <h1 className="cut">{cluster.id}</h1>
        <span className={'badge ' + (status !== 'Healthy' ? 'warn' : '')}>
          <i className="dot" />
          {status}
        </span>
      </div>
      <div className="repo">
        <button className="repo-name" onClick={() => history()}>
          <span className="brandIcon github" aria-hidden="true" />
          <span className="cut">{repository}</span>
        </button>
        <span className="sep" />
        <button onClick={() => history()}>
          <GitBranch size={16} />
          {branch}
        </button>
        <button onClick={() => history()}>
          <GitCommitHorizontal size={16} />
          <code>{revision}</code>
        </button>
      </div>
      <div className="stats">
        <Link to="/nodes">
          <Server size={18} />
          <b>{nodes.length}</b> Nodes
        </Link>
        <span className="sep" />
        <Link to="/applications">
          <LayoutGrid size={18} />
          <b>{apps.length}</b> Applications
        </Link>
        <span className="sep" />
        <Link to="/pods">
          <Box size={18} />
          <b>{pods.length}</b> Pods
        </Link>
      </div>
    </section>
  )
}

export function Overview() {
  const { snapshot } = useData()
  const apps = snapshot.apps
  return (
    <>
      <Summary />
      {snapshot.nodes.length ? (
        <Metrics title="Resource usage" scope="cluster" />
      ) : (
        <div className="banner info">
          <Cpu size={17} />
          No cluster machines to monitor.
        </div>
      )}
      <div className="columns">
        <Panel
          title={
            <>
              Applications <span className="count">{apps.length}</span>
            </>
          }
          action={
            <Link className="link" to="/applications">
              View all
            </Link>
          }
        >
          {apps.length ? (
            <AppRows apps={apps.slice(0, 6)} />
          ) : (
            <Empty>
              No applications installed.
              <Link className="link" to="/applications/add">
                Browse catalog
              </Link>
            </Empty>
          )}
        </Panel>
        <Panel
          title="Recent activity"
          action={
            <Link className="link" to="/activity">
              View all
            </Link>
          }
        >
          <Timeline limit={5} />
        </Panel>
      </div>
    </>
  )
}
