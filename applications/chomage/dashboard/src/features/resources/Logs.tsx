import type { LogEntry } from '@/data'
import { useData } from '@/data'
import { Empty, Search } from '@/ui'
import { NoMatches, useFilters, usePage } from './filters'

interface ResourceLog {
  title: string
  entries?: LogEntry[]
}

export function Logs({ resource }: { resource?: ResourceLog }) {
  const { snapshot, refresh, refreshing } = useData()
  const entries = resource ? resource.entries : snapshot.logs
  const { text, search, matches, query, update } = useFilters()
  const source = query.get('source') ?? ''
  const levels = ['Info', 'Warning', 'Error']
  const filter = query.get('level') ?? ''
  const level = levels.includes(filter) ? filter : ''
  const sources = [...new Set(entries?.map((entry) => entry.source))]
  if (source && !sources.includes(source)) sources.push(source)
  const results =
    entries?.filter(
      (row) =>
        (!source || row.source === source) &&
        (!level || row.level === level) &&
        matches([row.source, row.message, row.level, row.time].join(' ')),
    ) ?? []
  const { visible, pagination } = usePage(results, 100)
  return (
    <div className="stack">
      <div className="spread wrap">
        <h2 className="resourceLogTitle">{resource ? resource.title : 'Cluster'} logs</h2>
        <div className="row wrap logFilters">
          <Search label="Search logs" value={text} onChange={search} />
          <select
            aria-label="Log source"
            value={source}
            onChange={(event) => update({ source: event.target.value })}
          >
            <option value="">All sources</option>
            {sources.map((value) => (
              <option key={value}>{value}</option>
            ))}
          </select>
          <select
            aria-label="Log level"
            value={level}
            onChange={(event) => update({ level: event.target.value })}
          >
            <option value="">All levels</option>
            {levels.map((value) => (
              <option key={value}>{value}</option>
            ))}
          </select>
        </div>
      </div>
      <section className="logs panel" aria-label="Log entries">
        {!entries ? (
          <Empty>
            Log observations unavailable.{' '}
            <button className="link" onClick={refresh} disabled={refreshing}>
              {refreshing ? 'Refreshing…' : 'Retry'}
            </button>
          </Empty>
        ) : !entries.length ? (
          <Empty>No log entries yet.</Empty>
        ) : !visible.length ? (
          <NoMatches onClear={() => update({ q: undefined, level: undefined, source: undefined })} />
        ) : (
          visible.map((entry, i) => (
            <div key={entry.time + entry.source + i}>
              <time>{entry.time}</time>
              <span className={entry.level}>{entry.level.toUpperCase()}</span>
              <code>{entry.source}</code>
              <span>{entry.message}</span>
            </div>
          ))
        )}
      </section>
      {pagination}
    </div>
  )
}
