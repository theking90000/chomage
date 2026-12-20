import { useState } from 'react'
import { GitCommitHorizontal, History as HistoryIcon } from 'lucide-react'
import { useData } from '@/data'
import { Button, Dialog, Empty, Item, Panel } from '@/ui'
import { Patch } from './Patch'

export function History({ id, close }: { id?: string; close: () => void }) {
  const { snapshot } = useData()
  const entries = snapshot.history.filter((entry) => !id || entry.resourceIds.includes(id))
  const [revision, select] = useState<string>()
  const entry = entries.find((item) => item.revision === revision)
  if (entry)
    return (
      <Dialog
        title={
          <>
            <GitCommitHorizontal size={18} />
            {entry.message}
          </>
        }
        className="reviewDialog readOnly"
        onClose={close}
        footer={<Button onClick={() => select(undefined)}>Back to history</Button>}
      >
        <small>
          {entry.author} · {entry.age} · {entry.revision}
        </small>
        <Patch raw={entry.patch} />
      </Dialog>
    )
  return (
    <Dialog
      title={
        <>
          <HistoryIcon size={18} />
          Change history
        </>
      }
      onClose={close}
    >
      <Panel title={id ?? snapshot.branch}>
        {entries.map((item) => (
          <Item
            key={item.revision}
            icon={GitCommitHorizontal}
            title={item.message}
            subtitle={item.author + ' · ' + item.age}
            end={<code>{item.revision}</code>}
            onClick={() => select(item.revision)}
          />
        ))}
        {!entries.length && <Empty>No recent revisions available.</Empty>}
      </Panel>
    </Dialog>
  )
}
