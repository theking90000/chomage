import { useEffect, useState, lazy, Suspense } from 'react'
import { Fingerprint } from 'lucide-react'
import type { Session } from '@/data/source'
import { DashboardContext } from '@/data/context'
import { Button } from '@/ui'
import { SetupContext } from '@/features/install/context'
import type { Setup } from '@/features/install/setup'
import { Account } from '@/features/operations/System'
import { Shell, Brand } from './Shell'
import { useWorkspace } from './useWorkspace'
import { Loading } from './Loading'
import { Pages } from './Pages'

const Review = lazy(() => import('@/features/review/Review').then((m) => ({ default: m.Review })))
const History = lazy(() => import('@/features/review/History').then((m) => ({ default: m.History })))

function useInitialRead(session: Session) {
  const [loading, setLoading] = useState(Boolean(session.initialDelay))
  const [error, setError] = useState(session.initialFailure)
  useEffect(() => {
    const timer = window.setTimeout(() => setLoading(false), session.initialDelay)
    return () => window.clearTimeout(timer)
  }, [session])
  return { loading, error, retry: () => setError(undefined) }
}

export function Dashboard({ session }: { session: Session }) {
  const workspace = useWorkspace(session)
  const { data, open, overlay, notice, feedback } = workspace
  const { snapshot, refreshing } = data
  const { loading, error, retry } = useInitialRead(session)
  const [out, setOut] = useState(false)
  const [ack, setAck] = useState(new Set<string>())
  const [drafts, setDrafts] = useState(new Map<string, Setup>())
  function save(id: string, setup?: Setup) {
    setDrafts((previous) => {
      const next = new Map(previous)
      if (setup) next.set(id, setup)
      else next.delete(id)
      return next
    })
  }
  function toggle(id: string) {
    const next = new Set(ack)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setAck(next)
  }
  const dirty = (!workspace.accepted && data.count > 0) || drafts.size > 0
  useEffect(() => {
    if (!dirty) return
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = true
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [dirty])
  const close = () => open(undefined)
  const account = () => open({ type: 'account' })
  const signOut = () => setOut(true)
  if (out)
    return (
      <div className="login">
        <section className="panel stack">
          <Brand />
          <h1>Sign in to {snapshot.cluster.id}</h1>
          <p>Use your cluster identity to access the dashboard.</p>
          <Button variant="primary" icon={Fingerprint} onClick={() => setOut(false)}>
            Continue with {snapshot.providers.find((p) => p.type === 'sso')?.name ?? 'demo account'}
          </Button>
          <small>Demo sign-in · No credentials required</small>
        </section>
      </div>
    )

  return (
    <DashboardContext.Provider value={data}>
      <SetupContext.Provider value={{ drafts, save }}>
        <Shell alerts={snapshot.alerts.length - ack.size} account={account}>
          {loading ? (
            <Loading />
          ) : error ? (
            <div className="banner error" role="alert">
              {error}
              <Button onClick={retry}>Retry</Button>
            </div>
          ) : (
            <>
              {feedback?.status === 'accepted' && (
                <div className="banner info" role="status">
                  Demo submission {feedback.revision} accepted. Awaiting observation. Infrastructure has
                  not changed.
                  <button className="link" onClick={data.review}>
                    View submission
                  </button>
                </div>
              )}
              {!snapshot.account.canEdit && (
                <div className="banner">Read-only session. Editing requires write access.</div>
              )}
              {refreshing ? (
                <div className="banner info" role="status">
                  Refreshing observations…
                </div>
              ) : (
                snapshot.freshness !== 'current' && (
                  <div className="banner">
                    {snapshot.freshness === 'stale'
                      ? 'Observations are stale. Last updated 20 minutes ago.'
                      : 'Some observations are unavailable.'}
                    <button className="link" onClick={data.refresh}>
                      Retry
                    </button>
                  </div>
                )
              )}
              <Pages ack={ack} toggle={toggle} signOut={signOut} account={account} />
            </>
          )}
        </Shell>
        <Suspense fallback={null}>
          {overlay?.type === 'history' && <History id={overlay.id} close={close} />}
          {overlay?.type === 'review' && <Review workspace={workspace} session={session} />}
          {overlay?.type === 'account' && <Account close={close} signOut={signOut} />}
        </Suspense>
        <div role="status" id="notice">
          {notice}
        </div>
      </SetupContext.Provider>
    </DashboardContext.Provider>
  )
}
