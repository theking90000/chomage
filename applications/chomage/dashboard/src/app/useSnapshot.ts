import { useEffect, useState } from 'react'
import type { Snapshot } from '@/data'
import type { Session } from '@/data/source'

export function useSnapshot(session: Session, initial: Snapshot) {
  const [snapshot, setSnapshot] = useState(initial)
  const [refreshing, setRefreshing] = useState(Boolean(session.refreshing))
  const [error, setError] = useState<string>()
  useEffect(() => {
    if (!refreshing) return
    let active = true
    session
      .refresh()
      .then((next) => {
        if (!active) return
        setSnapshot(next)
        setError(undefined)
      })
      .catch(() => {
        if (active) setError('Could not refresh. Previous observations remain visible.')
      })
      .finally(() => {
        if (active) setRefreshing(false)
      })
    return () => {
      active = false
    }
  }, [session, refreshing])
  return { snapshot, refreshing, error, refresh: () => setRefreshing(true) }
}
