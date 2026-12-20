import { ChevronRight } from 'lucide-react'
import { Link } from 'react-router'
import { Meter } from '@/ui'
import { DraftMark, NodeLogo, NodeStatus } from './Identity'
import { nodePath } from './navigation'
import { type NodeView } from './model'
import { Sort } from './Sort'

export function NodeTable({ views }: { views: NodeView[] }) {
  return (
    <section className="panel nodeTable">
      <div className="nodeRow labels">
        <span>
          <Sort by="name">Node</Sort>
        </span>
        <span>
          <Sort by="role">Role</Sort>
        </span>
        <span>
          <Sort by="pods">Pods</Sort>
        </span>
        <span>
          <Sort by="cpu">CPU</Sort>
        </span>
        <span>
          <Sort by="memory">Memory</Sort>
        </span>
        <span>
          <Sort by="status">Status</Sort>
        </span>
      </div>
      {views.map((view) => (
        <Link key={view.node.id} to={nodePath(view.node.id)} className="nodeRow">
          <span className="row">
            <NodeLogo view={view} />
            <span>
              {view.node.id}
              <small>{view.node.ip}</small>
            </span>
          </span>
          <span>{view.node.role}</span>
          <span>
            {view.pods.length}
            <span className="resourceLabel"> pods</span>
          </span>
          <div>
            <span className="resourceLabel">CPU used</span>
            <Meter label="" value={view.node.cpuPercent} />
          </div>
          <div>
            <span className="resourceLabel">Memory used</span>
            {view.memoryPercent !== undefined ? (
              <Meter label="" value={view.memoryPercent} tone="green" />
            ) : (
              '—'
            )}
          </div>
          <span className="stack nodeFlags">
            <NodeStatus view={view} />
            {view.modified && <DraftMark />}
          </span>
          <ChevronRight size={16} className="dim" />
        </Link>
      ))}
    </section>
  )
}

export function NodeCard({ view }: { view: NodeView }) {
  const { node, modified } = view
  return (
    <Link to={nodePath(node.id)} className="panel tile stack entry">
      <div className="spread">
        <div className="row grow">
          <NodeLogo view={view} />
          <div className="grow">
            <h3 className="cut" title={node.id}>
              {node.id}
            </h3>
            <small>{node.role}</small>
          </div>
        </div>
        {modified && node.ready ? <DraftMark /> : <NodeStatus view={view} />}
      </div>
      <small>
        {node.vendor} · {node.architecture} · {node.cpuCores} vCPU
      </small>
      <Meter label="CPU usage" value={node.cpuPercent} />
      {view.memoryPercent === undefined ? (
        <small>Memory usage unavailable.</small>
      ) : (
        <Meter label="Memory used" value={view.memoryPercent} tone="green" />
      )}
      <div className="spread tileFoot">
        <span>{view.pods.length} pods</span>
        <span>{node.ip}</span>
      </div>
    </Link>
  )
}
