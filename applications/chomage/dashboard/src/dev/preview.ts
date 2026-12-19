import { createTwoFilesPatch } from 'diff'
import type { Resource } from '@/data'
import type { Draft, Change } from '@/data/draft'

// Illustrative files for the local demo. No live path, serialization or Git contract.
const folders = {
  Application: 'apps/',
  ClusterMember: '',
  Cluster: '',
  HTTPRoute: 'routes/',
  DNSZone: 'zones/',
  IngressEndpoint: 'ingress/',
  LoadBalancer: 'balancers/',
}
export function examplePath(resource: Resource) {
  return folders[resource.kind] + resource.id + '.yaml'
}

function document(resource?: Resource) {
  if (!resource) return ''
  const { kind, id, ...fields } = resource
  const rows = ['apiVersion: chomage.dev/v1', 'kind: ' + kind, 'metadata:', '  name: ' + id, 'spec:']
  for (const [key, value] of Object.entries(fields)) {
    if (value === undefined) continue
    if (
      typeof value === 'object' &&
      !Array.isArray(value) &&
      value !== null &&
      Object.keys(value).length
    ) {
      rows.push('  ' + key + ':')
      for (const [nested, property] of Object.entries(value)) {
        if (property !== undefined)
          rows.push('    ' + JSON.stringify(nested) + ': ' + JSON.stringify(property))
      }
    } else rows.push('  ' + key + ': ' + JSON.stringify(value))
  }
  return rows.join('\n') + '\n'
}

export function preview({ changes }: Draft) {
  const owners = new Map<string, Change>()
  const raw = Array.from(changes.values(), ({ before, after, resource }) => {
    const path = examplePath(resource)
    owners.set(path, { before, after, resource })
    const diff = createTwoFilesPatch(
      before ? 'a/' + path : '/dev/null',
      after ? 'b/' + path : '/dev/null',
      document(before),
      document(after),
    )
    const mode = !before ? 'new file mode 100644\n' : !after ? 'deleted file mode 100644\n' : ''
    return 'diff --git a/' + path + ' b/' + path + '\n' + mode + diff.slice(diff.indexOf('--- '))
  }).join('')
  return { raw, owners }
}
