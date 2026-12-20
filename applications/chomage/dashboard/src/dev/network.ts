import type {
  DNSProvider,
  DNSZone,
  HTTPRoute,
  IngressEndpoint,
  LoadBalancer,
  NetworkResource,
} from '@/features/network/model'

export const dnsProviders: DNSProvider[] = [
  { name: 'Cloudflare', credentialRef: 'cloudflare-dns', scope: 'public' },
  { name: 'OVH DNS', credentialRef: 'ovh-dns', scope: 'public' },
  { name: 'CoreDNS', credentialRef: 'cluster-dns', scope: 'private' },
]

const zones: DNSZone[] = [
  {
    kind: 'DNSZone',
    id: 'lab.example',
    domain: 'lab.example',
    provider: 'Cloudflare',
    scope: 'public',
    credentialRef: 'cloudflare-dns',
    ttl: 300,
  },
  {
    kind: 'DNSZone',
    id: 'home.arpa',
    domain: 'home.arpa',
    provider: 'CoreDNS',
    scope: 'private',
    credentialRef: 'cluster-dns',
    ttl: 300,
  },
  {
    kind: 'DNSZone',
    id: 'edge.example',
    domain: 'edge.example',
    provider: 'OVH DNS',
    scope: 'public',
    credentialRef: 'ovh-dns',
    ttl: 300,
  },
]

const endpoints: IngressEndpoint[] = [
  {
    kind: 'IngressEndpoint',
    id: 'ovh1',
    nodeId: 'ovh1',
    publicAddress: '192.0.2.10',
    privateAddress: '10.68.0.1',
  },
  {
    kind: 'IngressEndpoint',
    id: 'freak1',
    nodeId: 'freak1',
    publicAddress: '198.51.100.24',
    privateAddress: '10.68.0.2',
  },
  { kind: 'IngressEndpoint', id: 'arm1', nodeId: 'arm1', privateAddress: '10.68.0.3' },
]

const gateways: LoadBalancer[] = [
  {
    kind: 'LoadBalancer',
    id: 'public',
    scope: 'public',
    address: '203.0.113.80',
    interval: 10,
    threshold: 3,
  },
  {
    kind: 'LoadBalancer',
    id: 'private',
    scope: 'private',
    address: '10.68.0.250',
    interval: 10,
    threshold: 3,
  },
]

function publicRoute(appId: string): HTTPRoute {
  return {
    kind: 'HTTPRoute',
    id: appId,
    appId,
    zoneId: 'lab.example',
    hostname: appId + '.lab.example',
    port: 'http',
    issuer: 'ACME · DNS-01',
    targets: 'all',
    endpointIds: [],
    distribution: 'dnsRoundRobin',
    locality: 'any',
  }
}

const routes: HTTPRoute[] = [
  {
    kind: 'HTTPRoute',
    id: 'jellyfin',
    appId: 'jellyfin',
    zoneId: 'home.arpa',
    hostname: 'jellyfin.home.arpa',
    port: 'http',
    issuer: 'Internal CA',
    targets: 'selected',
    endpointIds: ['arm1'],
    distribution: 'single',
    locality: 'any',
  },
  publicRoute('sonarr'),
  publicRoute('radarr'),
  publicRoute('qbittorrent'),
  { ...publicRoute('nginx'), distribution: 'balancer', balancerId: 'public', algorithm: 'roundRobin' },
  publicRoute('kanidm'),
]

export const network: NetworkResource[] = [...zones, ...routes, ...endpoints, ...gateways]
