import { Empty, Panel } from '@/ui'
import { useData } from '@/data'
import { ReviewStrip } from '@/features/review/ReviewStrip'
import { Toggle, Choice } from './SettingsControls'
import type { NodeView } from './model'

export function NodeSettings({ view }: { view: NodeView }) {
  const { stage, snapshot } = useData()
  const { effective, base } = view
  const provider = snapshot.providers.find((p) => p.type === 'metrics')
  if (!effective) return <Empty>No cluster membership is declared for this node.</Empty>

  return (
    <div className="stack config">
      <Panel title="Scheduling">
        <Toggle
          label="Accept new workloads"
          hint="Turning this off keeps existing pods running."
          checked={effective.schedule}
          modified={base?.schedule !== effective.schedule}
          onChange={(schedule) => stage({ ...effective, schedule })}
        />
        <Choice
          label="Workload pool"
          hint="Placement label used by the scheduler."
          value={effective.pool}
          options={['System', 'General', 'Media', 'Storage']}
          modified={base?.pool !== effective.pool}
          onChange={(pool) => stage({ ...effective, pool })}
        />
      </Panel>
      <Panel title="Maintenance & monitoring">
        <Choice
          label="Maintenance window"
          value={effective.updates}
          options={['Sunday 03:00', 'Saturday 01:00', 'Manual']}
          modified={base?.updates !== effective.updates}
          onChange={(updates) => stage({ ...effective, updates })}
        />
        <Toggle
          label="Collect node metrics"
          hint={provider && 'Send host metrics to ' + provider.name + '.'}
          checked={effective.metric}
          modified={base?.metric !== effective.metric}
          onChange={(metric) => stage({ ...effective, metric })}
        />
      </Panel>
      <ReviewStrip />
    </div>
  )
}
