import type { Resource } from './model'
import type { Snapshot } from './model'
import type { Change, Draft } from './draft'

export type Submission =
  | { status: 'accepted'; revision: string }
  | { status: 'conflict'; message: string }
  | { status: 'rejected'; message: string }

export interface Session {
  initial: Snapshot
  initialDelay: number
  initialFailure?: string
  initialDraft?: Draft
  previewPath: (resource: Resource) => string
  preview: (draft: Draft) => { raw: string; owners: Map<string, Change> }
  submit: (draft: Draft, message: string) => Promise<Submission>
  refresh: () => Promise<Snapshot>
}
