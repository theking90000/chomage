import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { canEdit, errorText, fetchInstance, type ConfigFile, type Instance } from './api'

const pollPeriod = 30_000

// A newer revision can retain a draft only if the underlying document is
// unchanged. This also covers a new document when its path is still free.
export function canRetain(current: Instance, incoming: Instance, draft: ConfigFile) {
  const source = (state: Instance) => state.files.find(f => f.path === draft.path)?.content
  return current.instance === incoming.instance && current.gitops.repository === incoming.gitops.repository &&
    current.gitops.branch === incoming.gitops.branch && canEdit(incoming) &&
    current.push === incoming.push && source(current) === source(incoming)
}

export function useInstance(locked: boolean, saving: boolean) {
  const [state, setState] = useState<Instance>()
  const [incoming, setIncoming] = useState<Instance>()
  const [refreshing, setRefreshing] = useState(false)
  const [error, setError] = useState('')
  const [confirmed, setConfirmed] = useState('')
  const generation = useRef(0)
  const busy = useRef(false)
  const active = useRef({ state, locked, saving })
  useLayoutEffect(() => { active.current = { state, locked, saving } }, [state, locked, saving])

  // An explicit switch invalidates any queued response from a previous poll.
  const adopt = useCallback((snapshot: Instance) => {
    generation.current++
    busy.current = false
    setRefreshing(false)
    setIncoming(undefined)
    setState(snapshot)
  }, [])

  const fetchLatest = useCallback(async (afterCommit = false) => {
    if (!afterCommit && (busy.current || active.current.saving)) return
    const id = ++generation.current
    busy.current = true
    setRefreshing(true)
    if (afterCommit) {
      setIncoming(undefined)
      setState(undefined)
      setError('')
    }
    try {
      const latest = await fetchInstance()
      if (id !== generation.current) return
      const { state: current, locked: protect, saving: writing } = active.current
      if (writing && !afterCommit) return
      setConfirmed(new Date().toISOString())
      setError('')
      // The server binds the review token to the live Flux objects and both
      // projected Git keys. A rotation can leave the Git revision unchanged.
      const changed = current && (latest.csrf !== current.csrf || latest.revision !== current.revision || latest.instance !== current.instance ||
        latest.push !== current.push || canEdit(latest) !== canEdit(current))
      if (!afterCommit && protect && changed) {
        setIncoming(latest)
      } else {
        setIncoming(undefined)
        setState(latest)
      }
    } catch (e) {
      if (id === generation.current) setError(errorText(e))
    } finally {
      if (id === generation.current) {
        busy.current = false
        setRefreshing(false)
      }
    }
  }, [])

  useEffect(() => {
    const poll = () => { if (!document.hidden) void fetchLatest() }
    void fetchLatest()
    const timer = window.setInterval(poll, pollPeriod)
    document.addEventListener('visibilitychange', poll)
    return () => {
      generation.current++
      busy.current = false
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', poll)
    }
  }, [fetchLatest])

  return {
    state, incoming, refreshing, error, confirmed, adopt,
    refresh: () => { void fetchLatest() },
    afterCommit: () => { void fetchLatest(true) },
  }
}
