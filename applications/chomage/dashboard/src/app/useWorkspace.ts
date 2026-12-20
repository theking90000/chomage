import { useSnapshot } from './useSnapshot'
import { useEffect, useMemo, useState } from 'react'
import type { Session, Submission } from '@/data/source'
import {
  amend,
  blank,
  discard,
  keyOf,
  project,
  projectedApps,
  rollbackField,
  type Change,
} from '@/data/draft'
import type { Resource, Snapshot } from '@/data'
import type { DashboardData } from '@/data/context'

type Overlay = { type: 'review' } | { type: 'account' } | { type: 'history'; id?: string }

export function useWorkspace(session: Session, initial: Snapshot) {
  const { snapshot, refreshing, error, refresh } = useSnapshot(session, initial)
  const [draft, setDraft] = useState(() => session.initialDraft ?? blank(snapshot.revision))
  const [overlay, open] = useState<Overlay>()
  const [notice, notify] = useState('')
  const [feedback, feedbackFor] = useState<Submission | { status: 'sending' } | undefined>(
    session.initialSubmission,
  )
  const busy = feedback?.status === 'sending'
  const accepted = feedback?.status === 'accepted'
  const canEdit = snapshot.account.canEdit && !busy && !accepted && feedback?.status !== 'unknown'
  const resources = useMemo(() => project(snapshot, draft), [snapshot, draft])
  const apps = useMemo(() => projectedApps(snapshot, resources), [snapshot, resources])
  useEffect(() => {
    if (!notice) return
    const timer = window.setTimeout(() => notify(''), 2700)
    return () => window.clearTimeout(timer)
  }, [notice])

  useEffect(() => {
    // Only the accepted revision acknowledges the read-only submitted draft.
    if (feedback?.status !== 'accepted' || snapshot.revision !== feedback.revision) return
    setDraft(blank(snapshot.revision))
    feedbackFor(undefined)
    notify('Observed desired revision ' + snapshot.revision)
  }, [snapshot.revision, feedback])
  useEffect(() => {
    if (!draft.changes.size && (feedback?.status === 'rejected' || feedback?.status === 'conflict'))
      feedbackFor(undefined)
  }, [draft.changes.size, feedback])

  function edit(replacements: Resource[], deletions: Resource[] = []) {
    if (!canEdit) return
    setDraft((previous) => amend(previous, snapshot, replacements, deletions))
    if (feedback?.status === 'rejected') feedbackFor(undefined)
  }
  function undo(change: Change, field?: string) {
    if (!canEdit) return
    const next = field && rollbackField(change, field)
    if (next) edit([next])
    else setDraft((previous) => discard(previous, change.resource))
  }
  async function submit(message: string) {
    if (
      !canEdit ||
      refreshing ||
      !message.trim() ||
      draft.base !== snapshot.revision ||
      !draft.changes.size
    )
      return
    feedbackFor({ status: 'sending' })
    const result = await session.submit(draft, message).catch((): Submission => ({
      status: 'unknown',
      message:
        'Submission outcome unknown. Check the branch before trying again. This session cannot safely retry.',
    }))
    feedbackFor(result)
    if (result.status === 'accepted') open(undefined)
    if (result.status === 'conflict') refresh()
  }
  function rebase() {
    if (snapshot.revision === draft.base && feedback?.status === 'conflict') {
      refresh()
      return
    }
    // Explicitly re-review only when every edited preimage still matches.
    const current = new Map(snapshot.desired.map((resource) => [keyOf(resource), resource]))
    for (const [key, { before }] of draft.changes) {
      if (JSON.stringify(current.get(key)) !== JSON.stringify(before)) {
        feedbackFor({
          status: 'conflict',
          message: key + ' changed. Discard its draft and reapply your edit to the current resource.',
        })
        return
      }
    }
    setDraft({ ...draft, base: snapshot.revision })
    feedbackFor(undefined)
  }
  const data: DashboardData = {
    snapshot,
    resources,
    apps,
    canEdit,
    refreshing,
    count: draft.changes.size,
    discard: (resource) => {
      if (canEdit) setDraft((previous) => discard(previous, resource))
    },
    previewPath: session.previewPath,
    stage: (...items) => edit(items),
    remove: (r) => edit([], [r]),
    dirty: (r) => draft.changes.has(keyOf(r)),
    history: (id) => open({ type: 'history', id }),
    review: () => open({ type: 'review' }),
    notify,
    refresh,
    submitted: accepted,
  }
  return { data, overlay, open, notice, error, draft, undo, feedback, submit, rebase, busy, accepted }
}

export type Workspace = ReturnType<typeof useWorkspace>
