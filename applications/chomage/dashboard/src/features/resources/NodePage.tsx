import { useParams } from 'react-router'
import { useData } from '@/data'
import { NodeNetwork } from '@/features/network/ResourceRoutes'
import { NodeLogo, NodeStatus } from './Identity'
import { Logs } from './Logs'
import { NodeOverview } from './NodeOverview'
import { NodeSettings } from './NodeSettings'
import { MissingResource, Workspace } from './Workspace'
import { Workloads } from './Workloads'
import { nodeViews, type NodeView } from './model'

function Body({ view, tab }: { view: NodeView; tab: string }) {
  switch (tab) {
    case 'overview':
      return <NodeOverview view={view} />
    case 'settings':
      return <NodeSettings view={view} />
    case 'network':
      return <NodeNetwork nodeId={view.node.id} />
    case 'workloads':
      return <Workloads view={view} />
    case 'logs':
      return <Logs resource={{ title: view.node.id, entries: view.node.logs }} />
  }
}

export function NodePage() {
  const { id, tab = 'overview' } = useParams()
  const data = useData()
  const view = nodeViews(data).find((item) => item.node.id === id)
  if (!view) return <MissingResource collection="nodes" />

  const { node } = view
  return (
    <Workspace
      key={node.id}
      id={node.id}
      title={node.id}
      tab={tab}
      status={<NodeStatus view={view} />}
      logo={<NodeLogo view={view} />}
      modified={view.modified}
      meta={[node.role, node.vendor, node.architecture, node.ip]}
    >
      <Body view={view} tab={tab} />
    </Workspace>
  )
}
