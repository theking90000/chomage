import type { Resource, Snapshot } from '@/data'
import type { Session } from '@/data/source'
import { amend, blank, project, projectedApps, type Draft } from '@/data/draft'
import { plannedSidecars } from '@/features/resources/integrations'
import { fixture } from './snapshot'
import { preview, examplePath } from './preview'

function delay(ms: number) {
  return new Promise<void>((resolve) => window.setTimeout(resolve, ms))
}

// Only an explicit new observation changes what the UI presents as declared.
// Leave applied revision, actual deployments, measurements and probes untouched.
function observed(previous: Snapshot, draft: Draft, revision: string, message: string): Snapshot {
  const desired = project(previous, draft)
  const cluster = desired.find((resource) => resource.kind === 'Cluster') ?? previous.cluster
  const apps = projectedApps(previous, desired).map((app) => {
    const declaration = desired.find((r) => r.kind === 'Application' && r.id === app.id)
    if (declaration?.kind !== 'Application' || !declaration.installation) return app
    const template = previous.templates.find((t) => t.id === declaration.installation?.templateId)
    return !template
      ? app
      : {
          ...app,
          sidecar: plannedSidecars(declaration).join(', '),
          settings: {
            policy: { label: template.policy, hint: '', opts: template.choices },
            feature: { label: template.feature, hint: '' },
          },
        }
  })
  const author = previous.account.name
  const entry = {
    revision,
    message,
    author,
    age: 'Just now',
    patch: preview(draft).raw,
    resourceIds: [...draft.changes.keys()],
  }
  return {
    ...previous,
    revision,
    desired,
    cluster,
    apps,
    history: [entry, ...previous.history],
    events: [
      { type: 'revision', title: message, description: author + ' · ' + revision, age: 'Just now' },
      ...previous.events,
    ],
  }
}

function exampleDraft(initial: Snapshot) {
  const staged = initial.desired.flatMap<Resource>((r) => {
    if (r.kind === 'Application' && r.id === 'jellyfin')
      return [{ ...r, replicas: 2, policy: '8 Mbps' }]
    if (r.kind === 'ClusterMember' && r.id === 'freak1') return [{ ...r, schedule: false }]
    return []
  })
  return amend(blank(initial.revision), initial, staged)
}

export function createSession(scenario: string): Session {
  let current = fixture(scenario)
  const draft = ['draft', 'rejected', 'conflict', 'submitted', 'unknown'].includes(scenario)
    ? exampleDraft(current)
    : undefined
  let conflict = scenario === 'conflict'
  let submitted = 0
  function accept(changes: Draft, message: string) {
    const revision = 'demo-' + String(++submitted).padStart(4, '0')
    current = observed(current, changes, revision, message)
    return revision
  }
  const first = current
  return {
    initial: delay(scenario === 'loading' ? 8000 : 220).then(() =>
      scenario === 'error' ? { error: 'The cluster snapshot could not be loaded. Try again.' } : first,
    ),
    refreshing: scenario === 'refresh',
    initialDraft: draft,
    initialSubmission:
      draft && scenario === 'submitted'
        ? { status: 'accepted', revision: accept(draft, 'Update Jellyfin and scheduling') }
        : undefined,
    preview,
    previewPath: examplePath,
    async submit(changes, message) {
      await delay(800)
      if (conflict) {
        conflict = false
        current = { ...current, revision: 'b108ffe' }
        return {
          status: 'conflict',
          message: 'The branch moved. Keep your draft and review the new revision.',
        }
      }
      if (scenario === 'rejected')
        return {
          status: 'rejected',
          message: 'The writer rejected this change. Check your permissions and desired values.',
        }
      if (scenario === 'unknown') throw new Error('Demo timeout')
      return { status: 'accepted', revision: accept(changes, message) }
    },
    async refresh() {
      await delay(scenario === 'refresh' ? 5000 : 600)
      if (current.freshness !== 'current' && !submitted) current = fixture('default')
      return current
    },
  }
}
