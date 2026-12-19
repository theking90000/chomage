import type { App, Application, Cluster, ClusterMember, NodeInfo, Snapshot } from '@/data'
import seed from './cluster.json'
import { network, dnsProviders } from './network'
import { operations } from './operations'
import { templates } from './templates'
import { workspaceExample } from './workspaces/examples'
import { logSamples } from './workspaces/logs'
import { usage } from './metrics'

const cluster: Cluster = {
  kind: 'Cluster',
  id: seed.name,
  kube: 'v1.35.0',
  talos: 'v1.12.0',
  sync: '1 minute',
  mtu: 1420,
  keepalive: 25,
  subnet: '10.68.0.0/24',
  networkName: 'backbone',
}

export function fixture(scenario: string): Snapshot {
  const empty = scenario === 'empty'
  const bare = empty || scenario === 'no-apps'
  const partial = scenario === 'partial'
  const missingMetrics = scenario === 'unavailable'
  const nodes: NodeInfo[] = empty
    ? []
    : seed.nodes.map((node, i) => ({
        ...node,
        talos: cluster.talos,
        cpuPercent: [23, 42, 36][i] ?? 0,
        latency: [12, 18, 6][i] ?? 0,
        ready: true,
        logs: logSamples(['Talos', 'kubelet', 'containerd', 'WireGuard'], 'node'),
      }))
  const members: ClusterMember[] = nodes.map((node, i) => ({
    kind: 'ClusterMember',
    id: node.id,
    schedule: i !== 0,
    pool: ['System', 'General', 'Media'][i] ?? 'General',
    updates: 'Sunday 03:00',
    metric: true,
    forward: i === 0,
  }))
  const apps: App[] = bare
    ? []
    : seed.apps.map(
        ({
          id,
          name,
          icon,
          color,
          category,
          version,
          sidecar,
          settings,
          records,
          stats,
          businessTab,
        }) => {
          const focus = id === 'jellyfin'
          const absent = focus && scenario === 'desired-only'
          const unseen = absent || (partial && focus)
          const example = workspaceExample(id)
          return {
            id,
            name,
            icon,
            color,
            category,
            businessTab,
            sidecar,
            actual: absent
              ? undefined
              : {
                  version: focus && scenario === 'drift' ? '10.10.5' : version,
                  revision: seed.revision,
                  phase:
                    focus && scenario === 'failed'
                      ? 'failed'
                      : focus && scenario === 'pending'
                        ? 'pending'
                        : 'ready',
                },
            health: unseen ? undefined : focus && scenario === 'unhealthy' ? 'degraded' : 'healthy',
            businessIcon: example?.businessIcon,
            override: example?.override,
            stats: unseen ? [] : stats,
            records: unseen
              ? []
              : records.map((record, i) => ({
                  ...record,
                  id: record.title.toLowerCase().replace(/[^a-z0-9]+/g, '-'),
                  icon: focus ? ['Tv', 'Monitor', 'Smartphone'][i] : undefined,
                })),
            settings: {
              policy: {
                label: settings.policy.label,
                hint: settings.policy.hint,
                opts: settings.policy.opts,
              },
              feature: { label: settings.feature.label, hint: settings.feature.hint },
            },
            logs: unseen ? undefined : logSamples(sidecar ? [id, sidecar] : [id], 'app'),
          }
        },
      )
  const applications: Application[] = bare
    ? []
    : seed.apps
        .filter((a) => !(scenario === 'actual-only' && a.id === 'grafana'))
        .map((a) => ({
          kind: 'Application',
          id: a.id,
          version: a.version,
          replicas: a.replicas,
          policy: a.settings.policy.value,
          feature: a.settings.feature.value,
          sso: a.ssoEnabled,
          metrics: a.metricsEnabled,
          backups: a.backupsEnabled,
          sidecar: Boolean(a.sidecar),
          overrides: {},
        }))
  const pods = empty
    ? []
    : seed.pods
        .filter((p) => !(bare && p.app) && !(scenario === 'desired-only' && p.app === 'jellyfin'))
        .map((p) => ({
          ...p,
          ready: !(p.app === 'jellyfin' && ['pending', 'failed'].includes(scenario)),
        }))
  return {
    ...operations,
    ...(bare ? { events: [], volumes: [], providers: [], history: [], groups: [], alerts: [] } : {}),
    account: {
      name: 'theking90000',
      initials: 'TK',
      role: scenario === 'viewer' ? 'Viewer' : 'Administrator',
      canEdit: scenario !== 'viewer',
    },
    repository: seed.repository,
    branch: 'main',
    revision: seed.revision,
    appliedRevision: empty ? undefined : seed.revision,
    cluster,
    templates,
    dnsProviders,
    apps,
    nodes,
    pods,
    desired: [
      cluster,
      ...members,
      ...applications,
      ...(empty ? [] : network.filter((r) => !bare || r.kind !== 'HTTPRoute')),
    ],
    logs: empty
      ? []
      : logSamples(['Flux', 'Scheduler', 'Gateway', 'WireGuard', 'Restic', 'Kubernetes'], 'cluster'),
    metrics: missingMetrics ? {} : usage(nodes, apps),
    age: scenario === 'stale' ? '20 minutes ago' : 'Just now',
    platformOptions: {
      kube: ['v1.35.0', 'v1.35.1', 'v1.35.2'],
      talos: ['v1.12.0', 'v1.12.1', 'v1.12.2'],
      sync: ['1 minute', '5 minutes', '15 minutes'],
    },
    freshness: scenario === 'stale' ? 'stale' : partial || missingMetrics ? 'partial' : 'current',
  }
}
