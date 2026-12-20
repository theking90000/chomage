import { Activity, Database, Globe, ShieldCheck } from 'lucide-react'
import type { Application, Resource, Snapshot } from '@/data'

type Providers = Snapshot['providers']
const icons = { metrics: Activity, sso: ShieldCheck, routes: Globe, backups: Database }

export function plannedSidecars(app: Application): string[] {
  const config = app.installation
  if (!config) return []
  const names: string[] = []
  if (app.metrics && config.exporter) names.push(config.exporter)
  if (app.sso && config.access === 'Proxy') names.push('oauth2-proxy')
  return names
}

export function iconForProvider(type: Providers[number]['type']) {
  return icons[type]
}

export function connections(providers: Providers, app: Application | undefined, ingress: boolean) {
  return providers.filter(({ type }) => (type === 'routes' ? ingress : app?.[type]))
}

export function providersForApp(providers: Providers, resources: Resource[], id: string) {
  const app = resources.find((r) => r.kind === 'Application' && r.id === id)
  const ingress = resources.some((r) => r.kind === 'HTTPRoute' && r.appId === id)
  return connections(providers, app?.kind === 'Application' ? app : undefined, ingress)
}
