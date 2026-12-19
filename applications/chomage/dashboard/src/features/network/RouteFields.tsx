import type { ReactNode } from 'react'
import { Globe, Lock } from 'lucide-react'
import { TrafficPreview } from './TrafficPreview'
import { Field } from '@/ui'
import { algorithms, distributions, gatewayName, policies, targetLabels, type HTTPRoute } from './model'
import { address, issuers, moveRoute, type NetworkView, type Path } from './routing'

function Choice<T extends string>({
  label,
  value,
  labels,
  onChange,
}: {
  label: string
  value: T | undefined
  labels: Record<T, string>
  onChange: (value: T) => void
}) {
  return (
    <Field label={label}>
      <select
        value={value ?? ''}
        onChange={(event) => {
          const key = event.currentTarget.value
          if (isChoice(labels, key)) onChange(key)
        }}
      >
        {!value && (
          <option value="" disabled>
            Choose an option
          </option>
        )}
        {Object.keys(labels).map((key) => (
          <option key={key} value={key}>
            {isChoice(labels, key) && labels[key]}
          </option>
        ))}
      </select>
    </Field>
  )
}

function isChoice<T extends string>(labels: Record<T, string>, key: string): key is T {
  return Object.hasOwn(labels, key)
}

function TargetChoices({ path, onChange }: { path: Path; onChange: (ids: string[]) => void }) {
  const { eligible, zone, route } = path
  const unavailable = route.endpointIds.filter((id) => !eligible.some((node) => node.id === id))
  function toggle(id: string, checked: boolean) {
    if (!checked) return onChange(route.endpointIds.filter((key) => key !== id))
    onChange(route.distribution === 'single' ? [id] : [...route.endpointIds, id])
  }
  return (
    <div className="targetChoices" role="group" aria-label="Selected ingress nodes">
      {eligible.map((node) => (
        <label key={node.id} className="targetChoice">
          <input
            type="checkbox"
            checked={route.endpointIds.includes(node.id)}
            onChange={(event) => toggle(node.id, event.currentTarget.checked)}
          />
          <span>
            {node.nodeId}
            <small>{zone && address(node, zone.scope)}</small>
          </span>
        </label>
      ))}
      {unavailable.map((id) => (
        <label className="targetChoice" key={id}>
          <input type="checkbox" checked onChange={() => toggle(id, false)} />
          <span>
            {id}
            <small className="warn">Unavailable</small>
          </span>
        </label>
      ))}
    </div>
  )
}

interface RouteFieldsProps {
  view: NetworkView
  path: Path
  onChange: (route: HTTPRoute) => void
  action?: ReactNode
}

export function RouteFields({ view, path, onChange, action }: RouteFieldsProps) {
  const { zone, route } = path
  const zoneIssuers = issuers(zone?.scope ?? 'public')
  const gateways = view.gateways.filter((gateway) => gateway.scope === zone?.scope)
  const patch = (delta: Partial<HTTPRoute>) => onChange({ ...route, ...delta })
  function chooseDistribution(distribution: HTTPRoute['distribution']) {
    const next = { ...route, distribution }
    if (distribution === 'balancer') {
      next.algorithm = 'roundRobin'
      next.balancerId = gateways[0]?.id ?? ''
    } else {
      delete next.algorithm
      delete next.balancerId
      if (distribution === 'single') {
        next.targets = 'selected'
        next.endpointIds = route.endpointIds.slice(0, 1)
      }
    }
    onChange(next)
  }

  return (
    <div className="routing">
      <div className="spread routeLabel">
        <strong>DNS &amp; TLS</strong>
        {action}
      </div>
      <div className="inputPair">
        <Field label="DNS zone">
          <select
            value={route.zoneId}
            onChange={(event) => {
              const next = view.zones.find((item) => item.id === event.currentTarget.value)
              if (next) onChange(moveRoute(route, next, view))
            }}
          >
            {!zone && (
              <option value={route.zoneId} disabled>
                Choose a zone
              </option>
            )}
            {view.zones.map((item) => (
              <option key={item.id} value={item.id}>
                {item.domain}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Hostname">
          <input
            spellCheck={false}
            autoComplete="off"
            autoCapitalize="off"
            maxLength={253}
            value={route.hostname}
            onChange={(event) => patch({ hostname: event.currentTarget.value.toLowerCase() })}
          />
        </Field>
      </div>
      <small className="zoneInfo">
        {zone?.scope === 'private' ? <Lock size={14} /> : <Globe size={14} />}
        {zone
          ? zone.provider +
            ' · ' +
            (zone.scope === 'private' ? 'Private' : 'Public') +
            ' DNS · TTL ' +
            zone.ttl +
            's'
          : 'Select a DNS zone'}
      </small>
      <div className="inputPair">
        <Field label="Certificate issuer">
          <select
            value={route.issuer}
            onChange={(event) => patch({ issuer: event.currentTarget.value })}
          >
            {!zoneIssuers.includes(route.issuer) && (
              <option value={route.issuer} disabled>
                Choose an issuer
              </option>
            )}
            {zoneIssuers.map((name) => (
              <option key={name}>{name}</option>
            ))}
          </select>
        </Field>
        <Field label="Service port">
          <input
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            maxLength={15}
            value={route.port}
            onChange={(event) => patch({ port: event.currentTarget.value })}
          />
        </Field>
      </div>
      <div className="routeLabel">
        <strong>Traffic routing</strong>
      </div>
      <div className="inputPair">
        <Choice
          label="Ingress targets"
          value={route.targets}
          labels={targetLabels}
          onChange={(targets) =>
            patch({
              targets,
              endpointIds: [],
              distribution: route.distribution === 'single' ? 'dnsRoundRobin' : route.distribution,
            })
          }
        />
        <Choice
          label="Distribution"
          value={route.distribution}
          labels={distributions}
          onChange={chooseDistribution}
        />
      </div>
      {route.targets === 'followPods' && (
        <small>
          Only publish eligible ingress nodes hosting a ready pod for this app. Targets follow the pods
          when they move.
        </small>
      )}
      {route.targets === 'selected' && (
        <TargetChoices path={path} onChange={(endpointIds) => patch({ endpointIds })} />
      )}
      <div className="inputPair">
        <Choice
          label="Backend routing"
          value={route.locality}
          labels={policies}
          onChange={(locality) => patch({ locality })}
        />
        {route.distribution === 'balancer' && (
          <Choice
            label="Balancing algorithm"
            value={route.algorithm}
            labels={algorithms}
            onChange={(algorithm) => patch({ algorithm })}
          />
        )}
      </div>
      {route.distribution === 'balancer' && (gateways.length !== 1 || !path.gateway) && (
        <Field label="Load balancer">
          <select
            value={route.balancerId ?? ''}
            onChange={(event) => patch({ balancerId: event.currentTarget.value })}
          >
            {!path.gateway && (
              <option value={route.balancerId ?? ''} disabled>
                Choose a gateway
              </option>
            )}
            {gateways.map((item) => (
              <option key={item.id} value={item.id}>
                {gatewayName(item)} · {item.address}
              </option>
            ))}
          </select>
        </Field>
      )}
      <TrafficPreview path={path} />
    </div>
  )
}
