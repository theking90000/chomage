import { useState } from 'react'
import { Link } from 'react-router'
import { Archive, Box, Check, Database, Server, TriangleAlert } from 'lucide-react'
import { useData } from '@/data'
import { Button, Dialog, Empty, Item, Logo, Panel, Search, Status } from '@/ui'

export function Storage() {
  const { snapshot } = useData()
  const [selectedId, select] = useState<string>()
  const selected = snapshot.volumes.find((v) => v.appId === selectedId)
  const selectedApp = snapshot.apps.find((a) => a.id === selected?.appId)
  const apps = new Map(snapshot.apps.map((a) => [a.id, a]))
  return (
    <>
      <div className="title">
        <h1>Storage</h1>
      </div>
      <Panel title="Persistent volumes">
        {snapshot.volumes.map((volume) => {
          const app = apps.get(volume.appId)
          const latest = volume.snapshots[0]
          return (
            <Item
              key={volume.appId}
              leading={app && <Logo app={app} />}
              title={app?.name ?? volume.appId}
              subtitle={latest ? 'Last snapshot · ' + latest.date : 'No snapshots'}
              end={latest ? <Status>Backed up</Status> : <Status tone="muted">Unknown</Status>}
              onClick={() => select(volume.appId)}
            />
          )
        })}
        {!snapshot.volumes.length && <Empty>No persistent volumes observed.</Empty>}
      </Panel>
      {selected && (
        <Dialog
          title={
            <>
              <Database size={18} />
              {selectedApp?.name ?? selected.appId} backups
            </>
          }
          onClose={() => select(undefined)}
          footer={
            <Link className="btn" to={'/applications/' + encodeURIComponent(selected.appId)}>
              <Box size={16} />
              View app
            </Link>
          }
        >
          <Panel
            title={
              (snapshot.providers.find((p) => p.type === 'backups')?.name ?? 'Volume') + ' snapshots'
            }
          >
            {selected.snapshots.map((backup, i) => (
              <Item
                key={backup.date}
                icon={Archive}
                title={backup.date}
                subtitle={(i ? 'Scheduled' : 'Latest') + ' snapshot · ' + backup.size}
                end={<Status>Complete</Status>}
              />
            ))}
            {!selected.snapshots.length && <Empty>No snapshots available.</Empty>}
          </Panel>
        </Dialog>
      )}
    </>
  )
}

export function Alerts({
  acknowledged,
  toggle,
}: {
  acknowledged: Set<string>
  toggle: (id: string) => void
}) {
  const { snapshot, notify } = useData()
  const count = snapshot.alerts.length - acknowledged.size
  return (
    <>
      <div className="title">
        <h1>Alerts</h1>
        <span className="count">{count ? count + ' open' : acknowledged.size + ' acknowledged'}</span>
      </div>
      <div className="stack">
        {snapshot.alerts.map((alert) => {
          const ack = acknowledged.has(alert.title)
          const node = snapshot.nodes.find((n) => n.id === alert.node)
          const path = '/nodes/' + encodeURIComponent(alert.node)
          return (
            <Panel
              key={alert.title}
              title={snapshot.providers.find((p) => p.type === 'metrics')?.name ?? 'Monitoring'}
            >
              <Item
                to={path}
                icon={TriangleAlert}
                tone="orange"
                title={alert.title}
                subtitle={[
                  alert.node,
                  node && Math.round((node.requestedGiB * 100) / node.memoryGiB) + '% requested',
                  alert.age,
                ]
                  .filter(Boolean)
                  .join(' · ')}
                end={ack ? <Status>Acknowledged</Status> : <Status tone="orange">Warning</Status>}
              />
              <div className="inset stack">
                <p>{alert.description}</p>
                <div className="row wrap">
                  <Link className="btn primary" to={path}>
                    <Server size={16} />
                    Inspect {alert.node}
                  </Link>
                  <Button
                    icon={Check}
                    disabled={!snapshot.account.canEdit}
                    onClick={() => {
                      toggle(alert.title)
                      notify(ack ? 'Reopened locally' : 'Acknowledged for this session')
                    }}
                  >
                    {ack ? 'Reopen' : 'Acknowledge'}
                  </Button>
                </div>
              </div>
            </Panel>
          )
        })}
        {!snapshot.alerts.length && (
          <Panel>
            <Empty>No active alerts.</Empty>
          </Panel>
        )}
      </div>
    </>
  )
}

export function Pods() {
  const { snapshot } = useData()
  const [filter, setFilter] = useState('')
  const apps = new Map(snapshot.apps.map((a) => [a.id, a]))
  const pods = snapshot.pods.filter((p) =>
    [p.name, p.node, p.app].join(' ').toLowerCase().includes(filter.trim().toLowerCase()),
  )
  return (
    <>
      <div className="title wrap">
        <h1>
          Pods <span className="count">{pods.length}</span>
        </h1>
        <Search label="Find a pod" value={filter} onChange={setFilter} />
      </div>
      <Panel title="Workloads">
        {pods.map((p) => (
          <Item
            key={p.node + '/' + p.name}
            icon={Box}
            tone="green"
            title={p.name}
            subtitle={(p.app ? (apps.get(p.app)?.category ?? p.app) : 'System') + ' · ' + p.node}
            end={p.ready ? <Status>Running</Status> : <Status tone="orange">Pending</Status>}
            to={
              (p.app
                ? '/applications/' + encodeURIComponent(p.app)
                : '/nodes/' + encodeURIComponent(p.node)) + '/workloads'
            }
          />
        ))}
        {!pods.length && (
          <Empty>
            {filter ? (
              <>
                No matching pods.
                <button className="link" onClick={() => setFilter('')}>
                  Clear filter
                </button>
              </>
            ) : (
              'No pods observed.'
            )}
          </Empty>
        )}
      </Panel>
    </>
  )
}
