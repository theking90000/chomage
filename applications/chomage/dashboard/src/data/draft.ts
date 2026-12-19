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
    const before = changes.get(key)?.before ?? base.get(key)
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
  changes.delete(keyOf(resource))
  if (resource.kind === 'Application' && resource.installation) {
    for (const [key, change] of changes) {
      if (!change.before && change.after?.kind === 'HTTPRoute' && change.after.appId === resource.id)
        changes.delete(key)
    }
  }
  return { ...draft, changes }
}

export function rollbackField(change: Change, field: string) {
  const { before, after } = change
  if (!before || !after) return
  const reverted = { ...after }
  if (Object.hasOwn(before, field)) Object.assign(reverted, { [field]: Reflect.get(before, field) })
  else Reflect.deleteProperty(reverted, field)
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
