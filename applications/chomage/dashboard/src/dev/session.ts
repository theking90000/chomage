import type { Resource } from '@/data'
import type { Session } from '@/data/source'
import { amend, blank } from '@/data/draft'
import { fixture } from './snapshot'
import { preview, examplePath } from './preview'

function delay(ms: number) {
  return new Promise<void>((resolve) => window.setTimeout(resolve, ms))
}

export function createSession(scenario: string): Session {
  const initial = fixture(scenario)
  const staged = initial.desired.flatMap<Resource>((r) => {
    if (r.kind === 'Application' && r.id === 'jellyfin')
      return [{ ...r, replicas: 2, policy: '8 Mbps' }]
    if (r.kind === 'ClusterMember' && r.id === 'freak1') return [{ ...r, schedule: false }]
    return []
  })
  let conflict = scenario === 'conflict'
  return {
    initial,
    initialDelay: scenario === 'loading' ? 8000 : scenario === 'refresh' ? 0 : 220,
    initialFailure:
      scenario === 'error' ? 'The cluster snapshot could not be loaded. Try again.' : undefined,
    initialDraft: ['draft', 'rejected', 'conflict', 'submitted'].includes(scenario)
      ? amend(blank(initial.revision), initial, staged)
      : undefined,
    preview,
    previewPath: examplePath,
    async submit() {
      await delay(800)
      if (conflict) {
        conflict = false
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
      return { status: 'accepted', revision: 'demo-27f391e' }
    },
    async refresh() {
      await delay(scenario === 'refresh' ? 5000 : 600)
      if (scenario === 'conflict' && !conflict) return { ...initial, revision: 'b108ffe' }
      if (['stale', 'partial', 'unavailable'].includes(scenario)) return fixture('default')
      return initial
    },
  }
}
