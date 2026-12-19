import { createTwoFilesPatch } from 'diff'
import type { Resource } from '@/data'
import type { Draft } from '@/data/draft'
import type { ReviewFile } from '@/data/source'

// Illustrative files for the local demo. No live path, serialization or Git contract.
const folders = {
  Application: 'apps/',
  ClusterMember: '',
  Cluster: 'clusters/',
  HTTPRoute: 'routes/',
  DNSZone: 'zones/',
  IngressEndpoint: 'ingress/',
  LoadBalancer: 'balancers/',
}
export function examplePath(resource: Resource) {
  return folders[resource.kind] + resource.id + '.yaml'
}

interface Line {
  text: string
  field?: string
}

function document(resource?: Resource): Line[] {
  if (!resource) return []
  const { kind, id, ...fields } = resource
  const rows: Line[] = [
    'apiVersion: chomage.dev/v1',
    'kind: ' + kind,
    'metadata:',
    '  name: ' + JSON.stringify(id),
    'spec:',
  ].map((text) => ({ text }))
  for (const [key, value] of Object.entries(fields)) {
    if (value === undefined) continue
    if (typeof value === 'object' && !Array.isArray(value) && value !== null) {
      const nested = Object.entries(value).filter(([, v]) => v !== undefined)
      rows.push({ text: '  ' + key + ':' + (nested.length ? '' : ' {}') })
      for (const [name, property] of nested) {
        rows.push({
          text: '    ' + JSON.stringify(name) + ': ' + JSON.stringify(property),
          field: key + '.' + name,
        })
      }
    } else {
      const derived = key === 'sidecar' && resource.kind === 'Application' && resource.installation
      rows.push({ text: '  ' + key + ': ' + JSON.stringify(value), field: derived ? undefined : key })
    }
  }
  return rows
}

function serialize(lines: Line[]) {
  return lines.map((line) => line.text + '\n').join('')
}

function undoTargets(old: Line[], next: Line[]) {
  const fields = new Map<string, string>()
  const prior = new Map(old.map((row) => [row.field, row.text]))
  const current = new Set(next.map((row) => row.field))
  next.forEach(({ text, field }, i) => {
    if (field && text !== prior.get(field)) fields.set('+' + (i + 1), field)
  })
  old.forEach(({ field }, i) => {
    if (field && !current.has(field)) fields.set('-' + (i + 1), field)
  })
  return fields
}

export function preview({ changes }: Draft) {
  const owners = new Map<string, ReviewFile>()
  const raw = Array.from(changes.values(), (change) => {
    const { before, after, resource } = change
    const path = examplePath(resource)
    const old = document(before),
      next = document(after)
    owners.set(path, { change, fields: before && after ? undoTargets(old, next) : new Map() })
    const diff = createTwoFilesPatch(
      before ? 'a/' + path : '/dev/null',
      after ? 'b/' + path : '/dev/null',
      serialize(old),
      serialize(next),
    )
    const mode = !before ? 'new file mode 100644\n' : !after ? 'deleted file mode 100644\n' : ''
    return 'diff --git a/' + path + ' b/' + path + '\n' + mode + diff.slice(diff.indexOf('--- '))
  }).join('')
  return { raw, owners }
}
