import type { Resource, Snapshot } from './model'
import type { Change, Draft } from './draft'

export type Submission =
  | { status: 'accepted'; revision: string }
  | { status: 'conflict' | 'rejected' | 'unknown'; message: string }

export interface ReviewFile {
  change: Change
  // Undo targets are supplied with the preview. Rendering never guesses an edit from YAML text.
  fields: Map<string, string>
}
export interface Session {
  initial: Promise<Snapshot | { error: string }>
  initialDraft?: Draft
  initialSubmission?: Submission
  refreshing?: boolean
  previewPath: (resource: Resource) => string
  preview: (draft: Draft) => { raw: string; owners: Map<string, ReviewFile> }
  submit: (draft: Draft, message: string) => Promise<Submission>
  refresh: () => Promise<Snapshot>
}
