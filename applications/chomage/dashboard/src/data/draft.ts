import { needsSidecar } from './model'
import type { App, Resource, Snapshot } from './model'

// Each change remembers its preimage even if newer observations arrive.
export interface Change {
  before?: Resource
  after?: Resource
  resource: Resource
}
export interface Draft {
  base: string
  changes: Map<string, Change>
}
export const keyOf = ({ kind, id }: Resource) => kind + '/' + id
export const blank = (base: string): Draft => ({ base, changes: new Map() })

function normalize(resource: Resource) {
  return JSON.stringify(
    Object.entries(resource)
      .filter(([, v]) => v !== undefined)
      .sort(([a], [b]) => a.localeCompare(b)),
  )
}

export function amend(
  draft: Draft,
  snapshot: Snapshot,
  replacements: Resource[],
  deletions: Resource[] = [],
): Draft {
  const changes = new Map(draft.changes)
  const base = new Map(snapshot.desired.map((r) => [keyOf(r), r]))
  function update(resource: Resource, after?: Resource) {
    const key = keyOf(resource)
    const edit = changes.get(key)
    const before = edit ? edit.before : base.get(key)
    if (before && after ? normalize(before) === normalize(after) : !before && !after)
      changes.delete(key)
    else changes.set(key, { before, after, resource })
  }
  deletions.forEach((r) => update(r))
  replacements.forEach((r) => update(r, r))
  return { base: draft.changes.size ? draft.base : snapshot.revision, changes }
}

export function project(snapshot: Snapshot, draft: Draft) {
  const desired = new Map(snapshot.desired.map((r) => [keyOf(r), r]))
  for (const [key, { after }] of draft.changes) {
    if (after) desired.set(key, after)
    else desired.delete(key)
  }
  return [...desired.values()]
}

export function discard(draft: Draft, resource: Resource): Draft {
  const changes = new Map(draft.changes)
  const created = !changes.get(keyOf(resource))?.before
  changes.delete(keyOf(resource))
  if (created && resource.kind === 'Application' && resource.installation) {
    for (const [key, change] of changes) {
      if (!change.before && change.after?.kind === 'HTTPRoute' && change.after.appId === resource.id)
        changes.delete(key)
    }
  }
  return { ...draft, changes }
}

// Restore dependent values only when the selector that owns them changed.
// Other choices stay in the patch. Validation reports any remaining mismatch.
function rollbackGroup(before: Resource, after: Resource, field: string) {
  const groups: string[][] = []
  if (before.kind === 'HTTPRoute' && after.kind === 'HTTPRoute') {
    if (before.targets !== after.targets) groups.push(['targets', 'endpointIds'])
    if (before.distribution !== after.distribution)
      groups.push(['distribution', 'balancerId', 'algorithm'])
  }
  if (before.kind === 'DNSZone' && after.kind === 'DNSZone' && before.provider !== after.provider)
    groups.push(['provider', 'credentialRef'])
  if (before.kind === 'Application' && after.kind === 'Application' && after.installation) {
    if (before.metrics !== after.metrics) groups.push(['metrics', 'installation.exporter'])
    if (before.sso !== after.sso) groups.push(['sso', 'installation.group'])
    if (before.backups !== after.backups) groups.push(['backups', 'installation.retentionDays'])
  }
  return groups.find((group) => group.includes(field)) ?? [field]
}

export function rollbackField({ before, after }: Change, field: string) {
  if (!before || !after) return
  const reverted = structuredClone(after)
  for (const key of rollbackGroup(before, after, field)) {
    if (before.kind === 'Application' && reverted.kind === 'Application') {
      if (key.startsWith('overrides.')) {
        const id = key.slice('overrides.'.length)
        const value = before.overrides[id]
        if (value === undefined) delete reverted.overrides[id]
        else reverted.overrides[id] = value
        continue
      }
      if (key.startsWith('installation.') && reverted.installation && before.installation) {
        const property = key.slice('installation.'.length)
        Reflect.set(reverted.installation, property, Reflect.get(before.installation, property))
        continue
      }
    }
    if (Object.hasOwn(before, key)) Reflect.set(reverted, key, Reflect.get(before, key))
    else Reflect.deleteProperty(reverted, key)
  }
  if (reverted.kind === 'Application' && reverted.installation) {
    reverted.sidecar = needsSidecar(reverted)
  }
  return reverted
}

export function projectedApps(snapshot: Snapshot, resources: Resource[]): App[] {
  const additions = resources.flatMap((resource): App[] => {
    if (resource.kind !== 'Application' || !resource.installation) return []
    const { templateId } = resource.installation
    if (snapshot.apps.some((app) => app.id === resource.id)) return []
    const template = snapshot.templates.find((t) => t.id === templateId)
    return template
      ? [
          {
            id: resource.id,
            name: template.name,
            color: template.color,
            icon: template.icon,
            category: template.category,
            stats: [],
            records: [],
          },
        ]
      : []
  })
  return [...snapshot.apps, ...additions]
}
