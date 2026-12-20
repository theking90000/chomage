import { Server } from 'lucide-react'
import { useData } from '@/data'
import { Status, type Tone } from '@/ui'
import { appStatus, type AppView, type NodeView } from './model'

const tones: Record<ReturnType<typeof appStatus>, Tone> = {
  Healthy: 'green',
  Failed: 'pink',
  Degraded: 'pink',
  Unknown: 'muted',
  Unmanaged: 'muted',
  Staged: 'violet',
  Submitted: 'violet',
  Pending: 'orange',
  Drift: 'orange',
  Unobserved: 'muted',
}

export function AppStatus({ view }: { view: AppView }) {
  const state = appStatus(view)
  return <Status tone={tones[state]}>{state}</Status>
}

export function NodeStatus({ view }: { view: NodeView }) {
  return view.node.ready ? <Status>Ready</Status> : <Status tone="orange">Not ready</Status>
}

export function NodeLogo({ view }: { view: NodeView }) {
  return (
    <span className={'serverIcon n' + (view.index % 3)}>
      <Server size={22} aria-hidden="true" />
    </span>
  )
}

export function DraftMark() {
  const { submitted } = useData()
  return <span className="draftMark">{submitted ? 'Submitted' : 'Draft'}</span>
}
