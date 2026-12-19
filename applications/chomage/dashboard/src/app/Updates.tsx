import { useEffect, useRef } from 'react'
import { useData } from '@/data'
import type { Workspace } from './useWorkspace'

export function Updates({ workspace }: { workspace: Workspace }) {
  const { snapshot, refreshing, refresh } = useData()
  const { feedback, error } = workspace
  const ack = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (feedback?.status !== 'accepted') return
    window.scrollTo(0, 0)
    ack.current?.focus({ preventScroll: true })
  }, [feedback])
  return (
    <>
      {feedback?.status === 'accepted' && (
        <div ref={ack} className="banner info" role="status" tabIndex={-1}>
          Demo revision {feedback.revision} accepted. Waiting to observe the new desired state.
          <button className="link" onClick={refresh} disabled={refreshing}>
            Refresh
          </button>
        </div>
      )}
      {feedback?.status === 'unknown' && (
        <div className="banner" role="alert">
          {feedback.message}
        </div>
      )}
      {snapshot.appliedRevision && snapshot.appliedRevision !== snapshot.revision && (
        <div className="banner info">
          Desired revision {snapshot.revision} · Last applied {snapshot.appliedRevision}. Reconciliation
          pending.
        </div>
      )}
      {!snapshot.account.canEdit && (
        <div className="banner">Read-only session. Editing requires write access.</div>
      )}
      {refreshing ? (
        <div className="banner info" role="status">
          Refreshing observations…
        </div>
      ) : error || snapshot.freshness !== 'current' ? (
        <div className="banner">
          {error ??
            (snapshot.freshness === 'stale'
              ? 'Observations are stale. Last updated ' + snapshot.age + '.'
              : 'Some observations are unavailable.')}
          <button className="link" onClick={refresh}>
            Retry
          </button>
        </div>
      ) : null}
    </>
  )
}
