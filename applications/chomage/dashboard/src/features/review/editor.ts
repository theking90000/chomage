import type { App } from '@/data'
import type { ReviewFile } from '@/data/source'
import { appPath, nodePath, recordTab } from '@/features/resources/navigation'

export function editor({ change, fields }: ReviewFile, apps: App[]) {
  const { resource, before } = change
  const changed = new Set(fields.values())
  switch (resource.kind) {
    case 'Application': {
      if (resource.installation && !before)
        return '/applications/add/' + resource.installation.templateId
      const tab = apps.find((app) => app.id === resource.id)?.businessTab
      if (tab && Array.from(changed).some((field) => field.startsWith('overrides.')))
        return appPath(resource.id, recordTab(tab))
      if (
        [
          'metrics',
          'backups',
          'sso',
          'sidecar',
          'installation.retentionDays',
          'installation.group',
        ].some((field) => changed.has(field))
      )
        return appPath(resource.id, 'integrations')
      return appPath(resource.id, 'settings')
    }
    case 'ClusterMember':
      return nodePath(resource.id, changed.has('forward') ? 'network' : 'settings')
    case 'Cluster':
      return changed.has('mtu') || changed.has('keepalive')
        ? '/network/wireguard'
        : '/settings?platform=1'
    default:
      return '/network?edit=' + resource.kind + '/' + encodeURIComponent(resource.id)
  }
}
