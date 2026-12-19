import type { Resource } from '@/data'
export function editor(resource: Resource) {
  const id = encodeURIComponent(resource.id)
  switch (resource.kind) {
    case 'Application':
      return resource.installation
        ? '/applications/add/' + resource.installation.templateId
        : '/applications/' + id + '/settings'
    case 'ClusterMember':
      return '/nodes/' + id + '/settings'
    case 'Cluster':
      return '/settings'
    default:
      return '/network?edit=' + resource.kind + '/' + id
  }
}
