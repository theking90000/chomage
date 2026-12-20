import { needsSidecar } from '@/data/model'
import type { Application, Resource, Template, Snapshot } from '@/data'
import type { HTTPRoute } from '@/features/network/model'
import { hasGatewayProvider, newRoute } from '@/features/network/routing'

export interface Setup {
  name: string
  replicas: number
  namespace: string
  version: string
  policy: string
  feature: boolean
  size: string
  storageClass: string
  backups: boolean
  retention: number
  gateway: boolean
  sso: boolean
  group: string
  metrics: boolean
  routes: HTTPRoute[]
}

export function start(
  template: Template,
  resources: Resource[],
  snapshot: Snapshot,
  staged?: Application,
): Setup {
  const existing = staged?.installation
  const name = staged?.id ?? template.id
  const routes = staged
    ? resources.filter((r) => r.kind === 'HTTPRoute').filter((route) => route.appId === name)
    : []
  const enabled = (type: Snapshot['providers'][number]['type']) =>
    snapshot.providers.some((item) => item.type === type)
  const gateway = staged
    ? routes.length > 0
    : template.access !== 'Internal' && hasGatewayProvider(snapshot)
  return {
    name,
    replicas: staged?.replicas ?? 1,
    namespace: existing?.namespace ?? template.category.toLowerCase(),
    version: staged?.version ?? template.version,
    policy: staged?.policy ?? template.choices[0] ?? '',
    feature: staged?.feature ?? true,
    size: String(existing?.sizeGiB ?? template.sizeGiB),
    storageClass: existing?.storageClass ?? 'Replicated',
    backups: staged?.backups ?? enabled('backups'),
    retention: existing?.retentionDays ?? 14,
    gateway,
    routes: routes.length ? routes : [newRoute(name, resources)],
    sso: staged?.sso ?? (gateway && enabled('sso')),
    group:
      existing?.group ??
      snapshot.groups.find((g) => g.role === 'Operator')?.name ??
      snapshot.groups[0]?.name ??
      '',
    metrics: staged?.metrics ?? enabled('metrics'),
  }
}

export function proposed(template: Template, setup: Setup): Application {
  const {
    name,
    version,
    policy,
    feature,
    backups,
    metrics,
    gateway,
    group,
    size,
    namespace,
    storageClass,
    retention,
  } = setup
  const sso = gateway && setup.sso
  const app: Application = {
    kind: 'Application',
    id: name,
    version,
    replicas: setup.replicas,
    policy,
    feature,
    backups,
    sso,
    metrics,
    sidecar: false,
    overrides: {},
    installation: {
      templateId: template.id,
      namespace,
      sizeGiB: Number(size),
      storageClass,
      retentionDays: backups ? retention : undefined,
      access: template.access,
      group: sso ? group : undefined,
      database: template.database,
      exporter: metrics ? template.exporter : undefined,
    },
  }
  app.sidecar = needsSidecar(app)
  return app
}
