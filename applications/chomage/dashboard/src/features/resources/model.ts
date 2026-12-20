import type { App, NodeInfo, Pod, Application, ClusterMember, useData } from '@/data'

type Dashboard = Pick<ReturnType<typeof useData>, 'snapshot' | 'resources' | 'dirty' | 'submitted'>

function byId<T extends { id: string }>(items: T[]) {
  return new Map(items.map((item) => [item.id, item]))
}

function groupPods(pods: Pod[], key: 'app' | 'node') {
  const groups = new Map<string, Pod[]>()
  for (const pod of pods) {
    const id = pod[key]
    if (!id) continue
    const group = groups.get(id)
    if (group) group.push(pod)
    else groups.set(id, [pod])
  }
  return groups
}

export interface AppView {
  app: App
  base?: Application
  effective?: Application
  pods: Pod[]
  ready: number
  ingress: boolean
  modified: boolean
  submitted: boolean
}

export function applicationViews(
  { snapshot, resources, dirty, submitted }: Dashboard,
  apps: App[],
): AppView[] {
  const desired = byId(snapshot.desired.filter((r) => r.kind === 'Application'))
  const projected = byId(resources.filter((r) => r.kind === 'Application'))
  const routes = resources.filter((r) => r.kind === 'HTTPRoute')
  const exposed = new Set(routes.map((route) => route.appId))
  // Include the original owner when a route is removed or transferred.
  const before = snapshot.desired.filter((r) => r.kind === 'HTTPRoute')
  const changedRoutes = new Set([...routes, ...before].filter(dirty).map((route) => route.appId))
  const byApp = groupPods(snapshot.pods, 'app')
  return apps.map((app) => {
    const effective = projected.get(app.id)
    const pods = byApp.get(app.id) ?? []
    return {
      app,
      base: desired.get(app.id),
      effective,
      pods,
      ready: pods.filter((pod) => pod.ready).length,
      ingress: exposed.has(app.id),
      modified: (!!effective && dirty(effective)) || changedRoutes.has(app.id),
      submitted,
    }
  })
}

export interface NodeView {
  node: NodeInfo
  index: number
  base?: ClusterMember
  effective?: ClusterMember
  pods: Pod[]
  modified: boolean
  memoryPercent?: number
  requestPercent?: number
}

export function nodeViews({ snapshot, resources, dirty }: Dashboard): NodeView[] {
  const desired = byId(snapshot.desired.filter((r) => r.kind === 'ClusterMember'))
  const projected = byId(resources.filter((r) => r.kind === 'ClusterMember'))
  const byNode = groupPods(snapshot.pods, 'node')
  return snapshot.nodes.map((node, index) => {
    const effective = projected.get(node.id)
    return {
      node,
      index,
      base: desired.get(node.id),
      effective,
      pods: byNode.get(node.id) ?? [],
      modified: !!effective && dirty(effective),
      memoryPercent: node.memoryGiB > 0 ? Math.round((100 * node.usedGiB) / node.memoryGiB) : undefined,
      requestPercent:
        node.memoryGiB > 0 ? Math.round((100 * node.requestedGiB) / node.memoryGiB) : undefined,
    }
  })
}

export const readyCount = (view: AppView, separator = '/') =>
  [view.app.actual ? view.ready : '—', view.base?.replicas ?? '—'].join(separator)

export function differsFromGit({ app, base, ready }: AppView) {
  const actual = app.actual
  return Boolean(base && actual && (base.version !== actual.version || ready !== base.replicas))
}

export function appStatus(view: AppView) {
  const { app, base, effective } = view
  if (!base && effective) return view.submitted ? 'Submitted' : 'Staged'
  if (!base) return 'Unmanaged'
  if (!app.actual) return 'Unobserved'
  if (app.actual.phase === 'failed') return 'Failed'
  if (app.actual.phase === 'pending') return 'Pending'
  if (differsFromGit(view)) return 'Drift'
  if (!app.health) return 'Unknown'
  return app.health === 'healthy' ? 'Healthy' : 'Degraded'
}
