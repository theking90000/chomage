import type { ReactNode } from 'react'
import { Boxes, Globe, Network, Server, type LucideIcon } from 'lucide-react'
import { Status } from '@/ui'
import { algorithms, distributions, gatewayName, policies } from './model'
import type { Path } from './routing'

function Hop({
  icon: Icon,
  label,
  detail,
  children,
}: {
  icon: LucideIcon
  label: string
  detail: string
  children: ReactNode
}) {
  return (
    <div className="hop">
      <Icon size={16} />
      <div>
        <small>{label}</small>
        <b>{children}</b>
        <small>{detail}</small>
      </div>
    </div>
  )
}

export function TrafficPreview({ path }: { path: Path }) {
  const { route, zone, records, nodes, estimated, workloads, gateway } = path
  return (
    <div className="flowPreview">
      <div className="spread">
        <b>Traffic path</b>
        {zone &&
          (zone.scope === 'private' ? (
            <Status>Private network</Status>
          ) : (
            <Status tone="blue">Public endpoint</Status>
          ))}
      </div>
      <Hop
        icon={Globe}
        label={zone ? zone.provider + ' · A records · TTL ' + zone.ttl + 's' : 'No DNS zone'}
        detail={records.join(' · ') || 'No endpoints selected'}
      >
        {route.hostname || 'Enter a hostname'}
      </Hop>
      {gateway && (
        <Hop
          icon={Network}
          label={'Managed load balancer · ' + gatewayName(gateway)}
          detail={
            'Health check every ' +
            gateway.interval +
            's · ' +
            gateway.threshold +
            ' failures before removal'
          }
        >
          {route.algorithm && algorithms[route.algorithm]}
        </Hop>
      )}
      <Hop icon={Server} label={distributions[route.distribution]} detail={route.issuer + ' · HTTPS'}>
        {nodes.map((node) => node.nodeId).join(' · ') || 'Choose ingress nodes'}
      </Hop>
      <Hop
        icon={Boxes}
        label={policies[route.locality]}
        detail={
          (estimated ? 'Estimated placement' : 'Ready pods') + ' · ' + (workloads.join(', ') || 'None')
        }
      >
        {route.appId} · {route.port}
      </Hop>
    </div>
  )
}
