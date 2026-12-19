import { useState, lazy, Suspense, use } from 'react'
import { Fingerprint } from 'lucide-react'
import type { Session } from '@/data/source'
import type { Snapshot } from '@/data'
import { DashboardContext } from '@/data/context'
import { Button } from '@/ui'
import { SetupProvider } from '@/features/install/SetupProvider'
import { Account } from '@/features/operations/System'
import { Shell, Brand } from './Shell'
import { useWorkspace } from './useWorkspace'
import { Loading } from './Loading'
import { Pages } from './Pages'
import { Updates } from './Updates'

const Review = lazy(() => import('@/features/review/Review').then((m) => ({ default: m.Review })))
const History = lazy(() => import('@/features/review/History').then((m) => ({ default: m.History })))

function Workspace({ session, initial }: { session: Session; initial: Snapshot }) {
  const workspace = useWorkspace(session, initial)
  const { data, open, overlay, notice } = workspace
  const { snapshot } = data
  const [out, setOut] = useState(false)
  const [ack, setAck] = useState(new Set<string>())
  function toggle(id: string) {
    const next = new Set(ack)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setAck(next)
  }
  const close = () => open(undefined)
  const account = () => open({ type: 'account' })
  const signOut = () => setOut(true)
  return (
    <DashboardContext.Provider value={data}>
      <SetupProvider>
        {out ? (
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
        ) : (
          <>
            <Shell alerts={snapshot.alerts.length - ack.size} account={account}>
              <Updates workspace={workspace} />
              <Pages ack={ack} toggle={toggle} signOut={signOut} account={account} />
            </Shell>
            <Suspense fallback={null}>
              {overlay?.type === 'history' && <History id={overlay.id} close={close} />}
              {overlay?.type === 'review' && <Review workspace={workspace} session={session} />}
              {overlay?.type === 'account' && <Account close={close} signOut={signOut} />}
            </Suspense>
            <div role="status" id="notice">
              {notice}
            </div>
          </>
        )}
      </SetupProvider>
    </DashboardContext.Provider>
  )
}

function Initial({ error, retry }: { error?: string; retry?: () => void }) {
  return (
    <>
      <aside>
        <Brand />
      </aside>
      <main>
        <header className="row">Chomage</header>
        <div className="content">
          {error ? (
            <div className="banner error" role="alert">
              {error}
              <Button onClick={retry}>Retry</Button>
            </div>
          ) : (
            <Loading />
          )}
        </div>
      </main>
    </>
  )
}

function Read({ session }: { session: Session }) {
  const [request, setRequest] = useState(session.initial)
  const result = use(request)
  if ('error' in result)
    return (
      <Initial
        error={result.error}
        retry={() => setRequest(session.refresh().catch(() => ({ error: result.error })))}
      />
    )
  return <Workspace session={session} initial={result} />
}

export function Dashboard({ session }: { session: Session }) {
  return (
    <Suspense fallback={<Initial />}>
      <Read session={session} />
    </Suspense>
  )
}
