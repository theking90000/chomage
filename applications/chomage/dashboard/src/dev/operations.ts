import type { Snapshot } from '@/data'
import seed from './cluster.json'

const { revision } = seed

export const operations: Pick<
  Snapshot,
  'providers' | 'groups' | 'volumes' | 'history' | 'alerts' | 'events'
> = {
  providers: [
    { type: 'metrics', name: 'Prometheus', description: 'Metrics', to: '/applications/prometheus' },
    { type: 'sso', name: 'Kanidm', description: 'Single sign-on', to: '/applications/kanidm' },
    { type: 'routes', name: 'Gateway', description: 'Ingress', to: '/network' },
    {
      type: 'backups',
      name: 'Restic',
      schedule: 'Daily at 02:00',
      description: 'Backups',
      to: '/storage',
    },
  ],
  groups: [
    { name: 'cluster-admins', role: 'Administrator', description: 'Full cluster access · Git write' },
    { name: 'operators', role: 'Operator', description: 'Metrics, logs and Git review' },
    { name: 'viewers', role: 'Viewer', description: 'Read-only dashboards' },
  ],
  volumes: seed.apps
    .filter((app) => app.backupsEnabled)
    .map((app, index) => ({
      appId: app.id,
      snapshots: [index * 6 + 12 + 'm ago', 'Yesterday', '2 days ago'].map((date) => ({
        date,
        size: app.id === 'jellyfin' ? '2.4 GB' : 'Verified',
      })),
    })),
  alerts: [
    {
      id: 'memory-requests-ovh1',
      title: 'High memory requests',
      node: 'ovh1',
      age: '32m ago',
      description:
        'Pods have reserved 1.17 of 1.26 GiB, leaving about 92 MiB for new requests. Actual memory use is 0.82 GiB.',
    },
  ],
  events: [
    {
      type: 'sync',
      title: 'Flux reconciled main',
      description: 'Applied revision ' + revision,
      age: '2m ago',
    },
    {
      type: 'revision',
      title: 'Update Grafana to 11.6.1',
      description: 'theking90000 · ' + revision,
      age: '3m ago',
    },
    {
      type: 'backup',
      title: 'Backup completed',
      description: 'Jellyfin · 2.4 GB',
      age: '18m ago',
      to: '/storage',
    },
    {
      type: 'warning',
      title: 'High memory requests',
      description: 'ovh1 · 93% requested',
      age: '32m ago',
      to: '/alerts',
    },
    {
      type: 'pod',
      title: 'Deployment ready',
      description: 'Gitea · 1/1 pods',
      age: '46m ago',
      to: '/applications/gitea',
    },
    {
      type: 'network',
      title: 'WireGuard peer connected',
      description: 'arm1 · backbone',
      age: '1h ago',
      to: '/network/wireguard',
    },
    {
      type: 'check',
      title: 'All targets reachable',
      description: 'Prometheus · 36 targets',
      age: '2h ago',
      to: '/applications/prometheus',
    },
  ],
  history: [
    {
      revision,
      message: 'Update Grafana to 11.6.1',
      author: 'theking90000',
      age: '3m ago',
      resourceIds: ['Application/grafana'],
      patch: `diff --git a/apps/grafana.yaml b/apps/grafana.yaml
--- a/apps/grafana.yaml
+++ b/apps/grafana.yaml
@@ -4,4 +4,4 @@
   name: grafana
 spec:
-  version: "11.6.0"
+  version: "11.6.1"
   replicas: 2
`,
    },
  ],
}
