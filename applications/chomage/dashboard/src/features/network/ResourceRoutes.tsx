import { Globe, Network, Plus, Server } from 'lucide-react'
import { Link } from 'react-router'
import { useData, type NodeInfo } from '@/data'
import { Choice, Toggle } from '@/features/resources/SettingsControls'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Empty, Item, Panel, Status } from '@/ui'
import { distributions, type HTTPRoute } from './model'
import { hasGatewayProvider, type Path } from './routing'
import { useEditor } from './useEditor'

export function RouteRows({ paths, onOpen }: { paths: Path[]; onOpen: (item: HTTPRoute) => void }) {
  const { dirty, submitted } = useData()
  const label = submitted ? 'Submitted' : 'Draft'
  return paths.map(({ route, nodes, zone, error }) => (
    <Item
      key={route.id}
      icon={Globe}
      title={route.hostname}
      subtitle={[
        route.appId,
        distributions[route.distribution],
        nodes.map((node) => node.nodeId).join(', ') || 'No targets',
      ].join(' · ')}
      end={
        error ? (
          <Status tone="pink">Conflict</Status>
        ) : (
          <span className="count">
            {dirty(route) ? label : zone?.scope === 'private' ? 'Private' : 'Public'}
          </span>
        )
      }
      onClick={() => onOpen(route)}
    />
  ))
}

export function AppRoutes({ appId }: { appId: string }) {
  const { canEdit, snapshot } = useData()
  const { view, open, editor } = useEditor(true)
  const paths = view.routes.filter((route) => route.appId === appId).map((route) => view.resolve(route))
  const action = !canEdit ? undefined : !hasGatewayProvider(snapshot) ? (
    <small>Gateway provider unavailable</small>
  ) : view.zones.length ? (
    <button type="button" className="link" onClick={() => open({ kind: 'NewRoute', appId })}>
      <Plus size={16} />
      Add route
    </button>
  ) : (
    <Link className="link" to="/network/zones">
      Manage DNS zones
    </Link>
  )
  return (
    <Panel title="Ingress" action={action}>
      {paths.length ? (
        <RouteRows paths={paths} onOpen={open} />
      ) : (
        <Empty>Cluster only. No ingress routes configured.</Empty>
      )}
      {editor}
    </Panel>
  )
}

function Peer({ node, compact = false }: { node: NodeInfo; compact?: boolean }) {
  const observed = Number.isFinite(node.latency)
  const latency = observed ? node.latency + ' ms' : '—'
  return (
    <Item
      icon={compact ? Server : Network}
      tone={compact ? 'violet' : 'green'}
      title={node.id}
      subtitle={compact ? node.ip : node.ip + ' · ' + latency}
      end={
        observed ? (
          <Status>{compact ? latency : 'Connected'}</Status>
        ) : (
          <Status tone="muted">Unknown</Status>
        )
      }
      to={'/nodes/' + encodeURIComponent(node.id) + '/network'}
    />
  )
}

export function WireGuard() {
  const { snapshot, resources, stage } = useData()
  const cluster = resources.find((item) => item.kind === 'Cluster')
  const keepalive = cluster?.keepalive ? cluster.keepalive + ' seconds' : 'Disabled'
  return (
    <>
      <Panel title={'WireGuard · ' + snapshot.cluster.networkName}>
        {snapshot.nodes.length ? (
          snapshot.nodes.map((node) => <Peer node={node} key={node.id} />)
        ) : (
          <Empty>No network peers.</Empty>
        )}
      </Panel>
      {cluster && (
        <Panel title="Tunnel settings">
          <Choice
            label="WireGuard MTU"
            options={['1280', '1360', '1380', '1420']}
            value={String(cluster.mtu)}
            modified={cluster.mtu !== snapshot.cluster.mtu}
            onChange={(value) => stage({ ...cluster, mtu: Number(value) })}
          />
          <Choice
            label="Persistent keepalive"
            value={keepalive}
            options={['Disabled', '15 seconds', '25 seconds', '60 seconds']}
            modified={cluster.keepalive !== snapshot.cluster.keepalive}
            onChange={(value) =>
              stage({ ...cluster, keepalive: value === 'Disabled' ? 0 : parseInt(value, 10) })
            }
          />
        </Panel>
      )}
    </>
  )
}

export function NodeNetwork({ nodeId }: { nodeId: string }) {
  const { snapshot, resources, stage } = useData()
  const { view, open, editor } = useEditor()
  const member = resources.find(
    (resource) => resource.kind === 'ClusterMember' && resource.id === nodeId,
  )
  const original = snapshot.desired.find(
    (resource) => resource.kind === 'ClusterMember' && resource.id === nodeId,
  )
  const node = snapshot.nodes.find((item) => item.id === nodeId)
  const paths = view.routes
    .map((route) => view.resolve(route))
    .filter((path) => path.nodes.some((item) => item.nodeId === nodeId))
  const cluster = snapshot.cluster
  return (
    <div className="stack">
      <Panel title={'WireGuard · ' + cluster.networkName}>
        {node && (
          <Item
            icon={Network}
            title={node.ip}
            subtitle={cluster.subnet + ' · MTU ' + cluster.mtu}
            end={
              Number.isFinite(node.latency) ? (
                <Status>Connected</Status>
              ) : (
                <Status tone="muted">Unknown</Status>
              )
            }
          />
        )}
        {snapshot.nodes
          .filter((peer) => peer.id !== nodeId)
          .map((peer) => (
            <Peer key={peer.id} node={peer} compact />
          ))}
      </Panel>
      <Panel title="Ingress routes">
        {paths.length ? <RouteRows paths={paths} onOpen={open} /> : <Empty>No routes assigned.</Empty>}
      </Panel>
      {member?.kind === 'ClusterMember' && original?.kind === 'ClusterMember' && (
        <Panel title="Routing">
          <Toggle
            label="Forward WireGuard traffic"
            hint={'Route packets between ' + cluster.networkName + ' peers.'}
            checked={member.forward}
            modified={original.forward !== member.forward}
            onChange={(forward) => stage({ ...member, forward })}
          />
        </Panel>
      )}
      <ReviewStrip />
      {editor}
    </div>
  )
}
