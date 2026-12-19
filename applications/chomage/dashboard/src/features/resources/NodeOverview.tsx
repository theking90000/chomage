import { Box, Boxes, Cpu, HardDrive, MemoryStick, Network, ScrollText, Server } from 'lucide-react'
import { Link } from 'react-router'
import { useData } from '@/data'
import { Item, Meter, Panel, Status } from '@/ui'
import { Metrics } from '@/features/metrics'
import { NodeStatus } from './Identity'
import { nodePath } from './navigation'
import { type NodeView } from './model'

export function NodeOverview({ view }: { view: NodeView }) {
  const { snapshot } = useData()
  const { node, base } = view
  const available = Math.round((node.memoryGiB - node.requestedGiB) * 1024)
  const stats = [
    { label: 'CPU cores', value: node.cpuCores, icon: Cpu },
    { label: 'Allocatable', value: node.memoryGiB + ' GiB', icon: MemoryStick },
    { label: 'Pods', value: view.pods.length, icon: Box },
    { label: 'Disk used', value: node.diskPercent + '%', icon: HardDrive },
  ]
  return (
    <>
      <div className="bizStats panel">
        {stats.map(({ label, value, icon: Icon }) => (
          <div key={label}>
            <small className="row">
              <Icon size={16} />
              {label}
            </small>
            <strong>{value}</strong>
          </div>
        ))}
      </div>
      {base?.metric === false && (
        <div className="pending spread wrap">
          Metric collection is disabled in Git.
          <Link className="link" to={nodePath(node.id, 'settings')}>
            Settings
          </Link>
        </div>
      )}
      {(base?.metric !== false || Boolean(snapshot.metrics['node:' + node.id]?.length)) && (
        <Metrics title="Resource usage" scope={'node:' + node.id} />
      )}
      <div className="columns">
        <Panel
          title="Scheduling"
          action={
            <Link className="link" to={nodePath(node.id, 'workloads')}>
              View workloads
            </Link>
          }
        >
          {view.requestPercent === undefined || view.memoryPercent === undefined ? (
            <p className="inset">Memory capacity unavailable.</p>
          ) : (
            <div className="inset stack">
              <Meter
                label={'Memory requested · ' + node.requestedGiB + ' GiB'}
                value={view.requestPercent}
                tone={view.requestPercent > 90 ? 'orange' : 'violet'}
              />
              <Meter
                label={'Memory in use · ' + node.usedGiB + ' GiB'}
                value={view.memoryPercent}
                tone="green"
              />
              <p>
                {available >= 0
                  ? available + ' MiB available for new pod requests.'
                  : 'Requests exceed capacity by ' + -available + ' MiB.'}
              </p>
            </div>
          )}
          {base && (
            <Item
              icon={Boxes}
              title={base.schedule ? 'Allow new workloads' : 'No new workloads'}
              subtitle={base.pool + ' pool · Declared'}
              to={nodePath(node.id, 'settings')}
            />
          )}
        </Panel>
        <Panel title="Machine">
          <Item
            icon={Server}
            title="Talos Linux"
            subtitle={[
              node.talos || 'Version unknown',
              node.talos !== snapshot.cluster.talos && 'Desired ' + snapshot.cluster.talos,
            ]
              .filter(Boolean)
              .join(' · ')}
            end={<NodeStatus view={view} />}
            to="/settings"
          />
          <Item
            icon={Network}
            title="WireGuard"
            subtitle={node.ip}
            end={
              Number.isFinite(node.latency) ? (
                <Status>Connected</Status>
              ) : (
                <Status tone="muted">Unknown</Status>
              )
            }
            to={nodePath(node.id, 'network')}
          />
          <Item
            icon={ScrollText}
            title="System logs"
            subtitle="Talos · kubelet · containerd"
            to={nodePath(node.id, 'logs')}
          />
        </Panel>
      </div>
    </>
  )
}
