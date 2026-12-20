// Dashboard planning vocabulary. These are not wire types or supported CRDs.
export type Scope = 'public' | 'private'

export type DNSProvider = { name: string; credentialRef: string; scope: Scope }

export interface DNSZone {
  kind: 'DNSZone'
  id: string
  domain: string
  provider: string
  credentialRef: string
  scope: Scope
  ttl: number
}

export interface IngressEndpoint {
  kind: 'IngressEndpoint'
  id: string
  nodeId: string
  publicAddress?: string
  privateAddress: string
}

export interface LoadBalancer {
  kind: 'LoadBalancer'
  id: string
  scope: Scope
  address: string
  interval: number
  threshold: number
}

export interface HTTPRoute {
  kind: 'HTTPRoute'
  id: string
  appId: string
  zoneId: string
  hostname: string
  port: string
  issuer: string
  targets: 'all' | 'selected' | 'followPods'
  endpointIds: string[]
  distribution: 'dnsRoundRobin' | 'single' | 'balancer'
  balancerId?: string
  algorithm?: 'roundRobin' | 'leastConnections' | 'clientIpHash'
  locality: 'any' | 'preferLocal' | 'localOnly'
}

export type NetworkResource = DNSZone | HTTPRoute | IngressEndpoint | LoadBalancer

export const distributions = {
  dnsRoundRobin: 'DNS round robin',
  balancer: 'Load balancer',
  single: 'Single endpoint',
}

export const policies = {
  any: 'Any ready pod',
  preferLocal: 'Prefer local pods',
  localOnly: 'Local pods only',
}

export const targetLabels = {
  all: 'All ingress',
  selected: 'Selected nodes',
  followPods: 'Follow pods',
}

export const algorithms = {
  roundRobin: 'Round robin',
  leastConnections: 'Least connections',
  clientIpHash: 'Client IP hash',
}

export function gatewayName(gateway: LoadBalancer) {
  if (gateway.id === gateway.scope)
    return gateway.scope === 'public' ? 'Public gateway' : 'Private gateway'
  return gateway.id
}
