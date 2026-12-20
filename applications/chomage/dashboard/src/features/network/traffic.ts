import {
  ArrowLeftRight,
  ArrowUpRight,
  Boxes,
  Globe,
  Lock,
  Network,
  Server,
  type LucideIcon,
} from 'lucide-react'
import type { App, Resource } from '@/data'
import type { EditorTarget } from './Editor'
import { distributions, gatewayName, type HTTPRoute } from './model'
import { address, type Path } from './routing'

export interface Stop {
  key: string
  icon?: LucideIcon
  brand?: App
  title: string
  subtitle: string
  detail: string
  recordAnswers?: string
  draft?: boolean
  error?: string
  target?: EditorTarget
}

export interface TrafficPath {
  route: HTTPRoute
  privateDNS: boolean
  steps: {
    domain: Stop[]
    record: Stop[]
    distribution: Stop[]
    ingress: Stop[]
    application: Stop[]
  }
}

function distribution(path: Path, dirty: (resource: Resource) => boolean): Stop {
  const { gateway, route, records, zone } = path
  if (gateway) {
    return {
      key: gateway.id,
      icon: Network,
      title: 'Load balancer',
      subtitle: gateway.address,
      detail: gatewayName(gateway) + ' · Load balancer · ' + gateway.address,
      draft: dirty(gateway),
      target: gateway,
    }
  }

  if (route.distribution === 'balancer')
    return {
      key: 'missing/' + route.id,
      icon: Network,
      title: 'Load balancer',
      subtitle: 'Unavailable',
      detail: route.hostname,
      error: path.error,
      target: route,
    }
  const single = route.distribution === 'single'
  const answers = records.join(' · ')
  return {
    key: [route.distribution, zone?.scope, ...records].join('/'),
    icon: single ? ArrowUpRight : ArrowLeftRight,
    title: single ? 'Direct' : 'Round robin',
    subtitle: single
      ? 'Single endpoint'
      : 'DNS · ' + records.length + (records.length === 1 ? ' address' : ' addresses'),
    detail: distributions[route.distribution] + ' · ' + (answers || 'No endpoints'),
  }
}

function destination(path: Path, brand: App | undefined, dirty: (resource: Resource) => boolean): Stop {
  const { app, route, podCount, estimated, workloads } = path
  const placement = workloads.join(', ') || 'No ready pods'
  const count = estimated
    ? 'Plan · ' + podCount
    : app && app.replicas !== podCount
      ? podCount + ' ready / ' + app.replicas + ' desired'
      : podCount + (podCount === 1 ? ' pod' : ' pods')
  return {
    key: route.appId,
    icon: Boxes,
    brand,
    title: brand?.name ?? route.appId,
    subtitle: count,
    detail:
      route.appId + ' · ' + (estimated ? 'Estimated placement · ' : '') + placement + ' · ' + count,
    draft: app && dirty(app),
    target: app ?? route,
    error: !app ? 'No desired application. Edit the route.' : undefined,
  }
}

// Both the compact path and the map use the same labels, destinations and draft markers.
export function trafficPath(
  path: Path,
  brand: App | undefined,
  dirty: (resource: Resource) => boolean,
): TrafficPath {
  const { route, zone, nodes, records, gateway } = path
  const privateDNS = zone?.scope === 'private'
  const host =
    zone && route.hostname.endsWith('.' + zone.domain)
      ? route.hostname.slice(0, -zone.domain.length - 1)
      : zone?.domain === route.hostname
        ? '@'
        : route.hostname
  const recordChanged =
    dirty(route) || (zone && dirty(zone)) || (gateway ? dirty(gateway) : nodes.some(dirty))
  return {
    route,
    privateDNS,
    steps: {
      domain: [
        {
          key: route.zoneId,
          icon: privateDNS ? Lock : Globe,
          title: zone?.domain ?? route.zoneId,
          subtitle: zone?.provider ?? 'Zone unavailable',
          detail: zone
            ? [
                zone.domain,
                zone.provider,
                privateDNS ? 'Private DNS' : 'Public DNS',
                'TTL ' + zone.ttl + 's',
              ].join(' · ')
            : 'Select a DNS zone',
          draft: zone && dirty(zone),
          target: zone ?? route,
          error: zone ? undefined : path.error,
        },
      ],
      record: [
        {
          key: route.id,
          title: host,
          subtitle: records[0]
            ? records[0] + (records.length > 1 ? ' +' + (records.length - 1) : '')
            : 'No address',
          detail: route.hostname + ' · ' + (records.join(' · ') || 'No endpoints'),
          recordAnswers: records.join(' · ') || 'No endpoints',
          draft: recordChanged,
          target: route,
          error: path.error,
        },
      ],
      distribution: [distribution(path, dirty)],
      ingress: nodes.map((node) => {
        const ip = zone && address(node, zone.scope)
        return {
          key: node.id + '/' + zone?.scope,
          icon: Server,
          title: node.nodeId,
          subtitle: ip ?? '—',
          detail: node.nodeId + ' · ' + (ip ?? 'Address unavailable'),
          target: node,
          draft: dirty(node),
        }
      }),
      application: [destination(path, brand, dirty)],
    },
  }
}
