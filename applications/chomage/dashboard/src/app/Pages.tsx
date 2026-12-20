import { lazy, Suspense } from 'react'
import { Navigate, Routes, Route, Link } from 'react-router'
import { Empty, Panel } from '@/ui'
import { Applications, ApplicationPage, Nodes, NodePage, Logs } from '@/features/resources'
import { Overview, Timeline } from '@/features/operations/Overview'
import { Alerts, Pods, Storage } from '@/features/operations/Monitoring'
import { Access, Settings, Integrations } from '@/features/operations/System'
import { Loading } from './Loading'

const NetworkPage = lazy(() => import('@/features/network/NetworkPage'))
const Catalog = lazy(() => import('@/features/install/Catalog'))
const SetupPage = lazy(() => import('@/features/install/SetupPage'))
interface Props {
  ack: Set<string>
  toggle: (id: string) => void
  signOut: () => void
  account: () => void
}
export function Pages({ ack, toggle, signOut, account }: Props) {
  return (
    <Suspense fallback={<Loading />}>
      <Routes>
        <Route path="/" element={<Navigate to="/overview" replace />} />
        <Route path="/overview" element={<Overview />} />
        <Route path="/applications" element={<Applications />} />
        <Route path="/applications/add" element={<Catalog />} />
        <Route path="/applications/add/:templateId" element={<SetupPage />} />
        <Route path="/applications/:id/:tab?" element={<ApplicationPage />} />
        <Route path="/nodes" element={<Nodes />} />
        <Route path="/nodes/:id/:tab?" element={<NodePage />} />
        <Route path="/network/:tab?" element={<NetworkPage />} />
        <Route path="/pods" element={<Pods />} />
        <Route path="/storage" element={<Storage />} />
        <Route path="/alerts" element={<Alerts acknowledged={ack} toggle={toggle} />} />
        <Route path="/cluster-logs" element={<Logs />} />
        <Route
          path="/activity"
          element={
            <Panel title="Cluster activity">
              <Timeline />
            </Panel>
          }
        />
        <Route path="/integrations" element={<Integrations />} />
        <Route path="/access" element={<Access signOut={signOut} />} />
        <Route path="/settings" element={<Settings account={account} />} />
        <Route
          path="*"
          element={
            <Empty>
              Page unavailable.{' '}
              <Link className="link" to="/overview">
                Overview
              </Link>
            </Empty>
          }
        />
      </Routes>
    </Suspense>
  )
}
