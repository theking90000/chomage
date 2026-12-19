import type { NetworkResource, DNSProvider } from '@/features/network/model'

export interface Application {
  kind: 'Application'
  id: string
  version: string
  replicas: number
  policy: string
  feature: boolean
  sso: boolean
  metrics: boolean
  backups: boolean
  sidecar: boolean
  overrides: Record<string, string>
  installation?: {
    templateId: string
    namespace: string
    sizeGiB: number
    storageClass: string
    retentionDays?: number
    access: 'Internal' | 'Proxy' | 'OIDC'
    group?: string
    database?: string
    exporter?: string
  }
}

export function needsSidecar(app: Application) {
  return Boolean(
    (app.metrics && app.installation?.exporter) || (app.sso && app.installation?.access === 'Proxy'),
  )
}

export interface ClusterMember {
  kind: 'ClusterMember'
  id: string
  schedule: boolean
  pool: string
  updates: string
  metric: boolean
  forward: boolean
}

export interface Cluster {
  kind: 'Cluster'
  id: string
  kube: string
  talos: string
  sync: string
  mtu: number
  keepalive: number
  subnet: string
  networkName: string
}

export type Resource = Application | ClusterMember | Cluster | NetworkResource

export interface Template {
  id: string
  name: string
  icon: string
  color: string
  category: string
  description: string
  version: string
  sizeGiB: number
  access: 'Internal' | 'Proxy' | 'OIDC'
  database?: string
  policy: string
  choices: string[]
  feature: string
  exporter?: string
}

export interface LogEntry {
  source: string
  time: string
  message: string
  level: 'Info' | 'Warning' | 'Error'
}

export interface App {
  id: string
  name: string
  icon: string
  color: string
  category: string
  actual?: { version: string; phase: 'ready' | 'pending' | 'failed'; revision: string }
  health?: 'healthy' | 'degraded'
  sidecar?: string | null
  logs?: LogEntry[]
  businessTab?: string
  businessIcon?: string
  stats: { label: string; value: string }[]
  records: { id: string; title: string; subtitle: string; value: string; icon?: string }[]
  settings?: {
    policy: { label: string; opts: string[]; hint: string }
    feature: { label: string; hint: string }
  }
  override?: { label: string; options: string[] }
}

export interface NodeInfo {
  id: string
  ip: string
  role: string
  talos?: string
  vendor: string
  architecture: string
  cpuCores: number
  cpuPercent: number
  memoryGiB: number
  usedGiB: number
  requestedGiB: number
  diskPercent: number
  latency: number
  ready: boolean
  logs?: LogEntry[]
}

export interface Pod {
  name: string
  app: string | null
  node: string
  ready: boolean
}
export interface Metric {
  icon?: string
  label: string
  value: string
  unit: string
  detail?: string
  series: Record<number, number[]>
}

export interface Activity {
  type: 'sync' | 'revision' | 'backup' | 'warning' | 'pod' | 'network' | 'check'
  title: string
  description: string
  age: string
  to?: string
}

export interface Snapshot {
  revision: string
  repository: string
  branch: string
  appliedRevision?: string
  account: { name: string; initials: string; role: string; canEdit: boolean }
  desired: Resource[]
  cluster: Cluster
  apps: App[]
  nodes: NodeInfo[]
  pods: Pod[]
  logs?: LogEntry[]
  metrics: Record<string, Metric[]>
  templates: Template[]
  dnsProviders: DNSProvider[]
  events: Activity[]
  alerts: { id: string; title: string; node: string; age: string; description: string }[]
  providers: {
    type: 'metrics' | 'sso' | 'routes' | 'backups'
    name: string
    description: string
    schedule?: string
    to: string
  }[]
  volumes: { appId: string; snapshots: { date: string; size: string }[] }[]
  groups: { name: string; role: string; description: string }[]
  history: {
    revision: string
    message: string
    author: string
    age: string
    patch: string
    resourceIds: string[]
  }[]
  age: string
  platformOptions: Record<'kube' | 'talos' | 'sync', string[]>
  freshness: 'current' | 'stale' | 'partial'
}
