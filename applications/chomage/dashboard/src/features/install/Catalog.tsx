import { Link, useSearchParams } from 'react-router'
import { Activity, ChevronRight, Database, HardDrive, Layers, Network, ShieldCheck } from 'lucide-react'
import { useData, type Template } from '@/data'
import { Empty, Logo, Search, Status } from '@/ui'
import { useSetups } from './context'

function Card({ template }: { template: Template }) {
  const { snapshot, resources, submitted } = useData()
  const { drafts } = useSetups()
  const selected = resources.find(
    (r) => r.kind === 'Application' && r.installation?.templateId === template.id,
  )
  const installed =
    selected && snapshot.desired.some((r) => r.kind === 'Application' && r.id === selected.id)
  const target =
    selected && installed ? '/applications/' + selected.id : '/applications/add/' + template.id
  return (
    <Link className="panel storeCard" to={target}>
      <div className="spread">
        <div className="row">
          <Logo app={template} />
          <div>
            <h3>{template.name}</h3>
            <small>{template.category}</small>
          </div>
        </div>
        {installed ? (
          <Status tone="blue">Declared</Status>
        ) : selected || drafts.has(template.id) ? (
          <span className="count">{selected ? (submitted ? 'Submitted' : 'In review') : 'Draft'}</span>
        ) : (
          <ChevronRight size={18} className="dim" />
        )}
      </div>
      <p>{template.description}</p>
      <div className="caps">
        <span>
          <HardDrive size={14} />
          {template.sizeGiB} GiB
        </span>
        <span>
          <Activity size={14} />
          Metrics
        </span>
        {template.access === 'Internal' ? (
          <span>
            <Network size={14} />
            Internal
          </span>
        ) : (
          <span>
            <ShieldCheck size={14} />
            {template.access === 'Proxy' ? 'SSO proxy' : 'OIDC'}
          </span>
        )}
        {template.database && (
          <span>
            <Database size={14} />
            {template.database}
          </span>
        )}
        {template.exporter && (
          <span>
            <Layers size={14} />
            Exporter
          </span>
        )}
      </div>
    </Link>
  )
}

export default function Catalog() {
  const { snapshot } = useData()
  const [query, update] = useSearchParams()
  const text = query.get('q') ?? ''
  const category = query.get('category') ?? 'All'
  const choices = ['All', ...new Set(snapshot.templates.map((t) => t.category))]
  const templates = snapshot.templates.filter(
    (t) =>
      (category === 'All' || category === t.category) &&
      [
        t.name,
        t.category,
        t.description,
        t.database,
        t.exporter,
        t.access,
        'Metrics',
        t.access === 'Proxy' ? 'SSO' : '',
      ]
        .join(' ')
        .toLowerCase()
        .includes(text.trim().toLowerCase()),
  )
  function change(key: string, value: string) {
    const next = new URLSearchParams(query)
    if (value) next.set(key, value)
    else next.delete(key)
    update(next, { replace: true })
  }
  return (
    <>
      <div className="storeHeading">
        <h1>Add application</h1>
        <p>
          Choose an application to configure for <b>{snapshot.cluster.id}</b>.
        </p>
      </div>
      <div className="spread storeFilters">
        <Search label="Search catalog" value={text} onChange={(v) => change('q', v)} />
        <div className="storeGroups" role="group" aria-label="Category">
          {choices.map((c) => (
            <button
              key={c}
              className={category === c ? 'chosen' : ''}
              aria-pressed={category === c}
              onClick={() => change('category', c === 'All' ? '' : c)}
            >
              {c}
            </button>
          ))}
        </div>
      </div>
      <div className="catalog">
        {templates.map((t) => (
          <Card template={t} key={t.id} />
        ))}
      </div>
      {!templates.length && (
        <Empty>
          No matching applications.
          <button className="link" onClick={() => update({})}>
            Clear filters
          </button>
        </Empty>
      )}
    </>
  )
}
