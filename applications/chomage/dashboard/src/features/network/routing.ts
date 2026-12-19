import type { Application, Pod, Resource, Snapshot } from '@/data'
import type { DNSZone, HTTPRoute, IngressEndpoint, Scope } from './model'
import { addressError, isDomain, isPort, zoneError } from './validation'

export function hasGatewayProvider(snapshot: Snapshot) {
  return snapshot.providers.some(({ type }) => type === 'routes')
}

export function issuers(scope: Scope) {
  return [
    ...(scope === 'private' ? ['Internal CA'] : ['ACME · DNS-01', 'ACME · HTTP-01']),
    'Existing wildcard',
  ]
}

export function newRoute(appId: string, resources: Resource[], zoneId?: string): HTTPRoute {
  const zones = resources.filter((resource) => resource.kind === 'DNSZone')
  const zone = zones.find((zone) => zone.id === zoneId) ?? zones[0]
  const ids = new Set(
    resources.filter((resource) => resource.kind === 'HTTPRoute').map((route) => route.id),
  )
  let id = appId
  for (let n = 2; ids.has(id); n++) id = appId + '-' + n
  return {
    kind: 'HTTPRoute',
    id,
    appId,
    zoneId: zone?.id ?? '',
    hostname: zone ? id + '.' + zone.domain : id,
    port: 'http',
    issuer: zone?.scope === 'private' ? 'Internal CA' : 'ACME · DNS-01',
    targets: 'all',
    endpointIds: [],
    distribution: 'dnsRoundRobin',
    locality: 'any',
  }
}

export function address(node: IngressEndpoint, scope: Scope) {
  return scope === 'private' ? node.privateAddress : node.publicAddress
}

// A deterministic estimate for a new installation only. Never merge estimates into observed pods.
export function estimatePlacement(app: Application, resources: Resource[]): Pod[] {
  const members = resources
    .filter((resource) => resource.kind === 'ClusterMember')
    .filter((member) => member.schedule)
  if (!members.length) return []
  return Array.from({ length: app.replicas }, (_, i) => i).flatMap((index) => {
    const member = members[index % members.length]
    return member ? [{ name: app.id + '-' + index, app: app.id, node: member.id, ready: false }] : []
  })
}

function readyPods(pods: Pod[]) {
  const byApp = new Map<string, Pod[]>()
  for (const pod of pods) {
    if (!pod.app) continue
    const list = byApp.get(pod.app) ?? []
    if (pod.ready) list.push(pod)
    byApp.set(pod.app, list)
  }
  return byApp
}

// Index the same projection once for all routes shown in a view.
export function networkView(resources: Resource[], pods: Pod[]) {
  const applications = resources.filter((resource) => resource.kind === 'Application')
  const zones = resources.filter((resource) => resource.kind === 'DNSZone')
  const gateways = resources.filter((resource) => resource.kind === 'LoadBalancer')
  const endpoints = resources.filter((resource) => resource.kind === 'IngressEndpoint')
  const routes = resources.filter((resource) => resource.kind === 'HTTPRoute')
  const placement = readyPods(pods)
  const owners = new Map<string, string[]>()
  for (const route of routes) {
    const host = route.hostname.toLowerCase()
    const ids = owners.get(host) ?? []
    ids.push(route.id)
    owners.set(host, ids)
  }

  function resolve(route: HTTPRoute, estimate = false) {
    const zone = zones.find((z) => z.id === route.zoneId)
    const app = applications.find((a) => a.id === route.appId)
    const scope = zone?.scope
    const eligible = scope ? endpoints.filter((node) => address(node, scope)) : []
    const estimated = estimate || (!!app?.installation && !placement.has(route.appId))
    const localPods =
      estimated && app ? estimatePlacement(app, resources) : (placement.get(route.appId) ?? [])
    const workloads = [...new Set(localPods.map((pod) => pod.node))]
    const selected = new Set(route.endpointIds)
    const nodes = eligible.filter((node) =>
      route.targets === 'selected'
        ? selected.has(node.id)
        : route.targets === 'followPods'
          ? workloads.includes(node.nodeId)
          : true,
    )
    const balanced = route.distribution === 'balancer'
    const gateway = balanced
      ? gateways.find((item) => item.scope === scope && item.id === route.balancerId)
      : undefined
    const direct = nodes.flatMap((node) => (scope && address(node, scope)) || [])
    const records = balanced ? (gateway ? [gateway.address] : []) : [...new Set(direct)]
    const missing = nodes.filter((node) => !workloads.includes(node.nodeId)).map((node) => node.nodeId)

    function diagnose() {
      if (!zone) return 'Select a managed DNS zone.'
      if (!app) return 'Select an existing or staged application.'
      if (app?.installation?.access === 'Internal')
        return 'This application only supports internal access.'
      if (
        !isDomain(route.hostname) ||
        (route.hostname !== zone.domain && !route.hostname.endsWith('.' + zone.domain))
      )
        return 'Use a valid hostname in ' + zone.domain + '.'
      if (owners.get(route.hostname)?.some((id) => id !== route.id))
        return 'Another route already owns ' + route.hostname + '.'
      if (!isPort(route.port)) return 'Use a named service port or a number from 1 to 65535.'
      if (!issuers(zone.scope).includes(route.issuer))
        return 'Select a certificate issuer for this zone.'
      if (route.targets === 'selected' && nodes.length !== selected.size)
        return 'An ingress target is unavailable for this zone. Update your selection.'
      if (!nodes.length && route.targets === 'followPods')
        return 'No eligible ingress node hosts a pod. Change the DNS zone or select different targets.'
      if (!nodes.length) return 'Select at least one ingress node.'
      if (route.distribution === 'single' && nodes.length !== 1)
        return 'Select exactly one node for a single endpoint.'
      if (balanced && (!gateway || !route.algorithm))
        return 'Choose a compatible load balancer and algorithm.'
      if (route.locality === 'localOnly' && missing.length)
        return (
          'No local pod on ' +
          missing.join(', ') +
          '. Select a node with a pod or change the traffic policy.'
        )
    }

    return {
      route,
      zone,
      app,
      gateway,
      nodes,
      eligible,
      records,
      workloads,
      estimated,
      podCount: localPods.length,
      error: diagnose(),
    }
  }

  return { applications, zones, gateways, endpoints, routes, resolve }
}

export type NetworkView = ReturnType<typeof networkView>
export type Path = ReturnType<NetworkView['resolve']>

export function resolveRoute(route: HTTPRoute, resources: Resource[], pods: Pod[], estimate = false) {
  return networkView(resources, pods).resolve(route, estimate)
}

export function validateNetwork(resources: Resource[], snapshot: Snapshot): string[] {
  const { endpoints, gateways, zones, routes, resolve } = networkView(resources, snapshot.pods)
  const errors: string[] = []
  const addresses = [...endpoints, ...gateways]
  for (const item of addresses) {
    const error = addressError(item, addresses)
    if (error) errors.push(item.id + ' · ' + error)
  }
  for (const zone of zones) {
    const error = zoneError(zone, zones)
    if (error) errors.push(zone.domain + ' · ' + error)
  }
  if (routes.length && !hasGatewayProvider(snapshot)) errors.push('No gateway provider is available.')
  const routeIds = new Set<string>()
  for (const route of routes) {
    if (routeIds.has(route.id)) errors.push('Duplicate route ID ' + route.id + '.')
    routeIds.add(route.id)
    const error = resolve(route).error
    if (error) errors.push(route.hostname + ' · ' + error)
  }
  return errors
}

export function moveRoute(route: HTTPRoute, zone: DNSZone, view: NetworkView): HTTPRoute {
  const previous = view.zones.find((z) => z.id === route.zoneId)
  const name = route.hostname
  const prefix =
    previous && (name === previous.domain || name.endsWith('.' + previous.domain))
      ? name.slice(0, -previous.domain.length)
      : route.appId + '.'
  const next = {
    ...route,
    hostname: prefix + zone.domain,
    zoneId: zone.id,
    issuer: zone.scope === 'private' ? 'Internal CA' : 'ACME · DNS-01',
  }
  if (next.distribution === 'balancer')
    next.balancerId = view.gateways.find((item) => item.scope === zone.scope)?.id ?? ''
  return next
}
