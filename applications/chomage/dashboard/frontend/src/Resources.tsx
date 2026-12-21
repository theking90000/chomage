import { useState } from 'react'
import { observed, recorded, sourceFile, type Kind, type Machine, type Application } from './api'
import { Readiness, Revision } from './Delivery'
import { AddButton, Definitions, FileAction, Heading, Icon, ObservedAt, Panel, sections, Timestamp, useDashboard, type Tone } from './ui'

const role = (value: string) => value === 'controlplane' ? 'Control plane' : value === 'worker' ? 'Worker' : value || 'Unknown'

function machineStatus(m: Machine, hasObservation: boolean): [Tone, string] {
  if (!hasObservation || !m.phase || m.phase === 'unknown') return ['neutral', 'Unknown']
  const statuses: Record<string, string> = {
    'identity-mismatch': 'Identity mismatch', foreign: 'Foreign cluster', unreachable: 'Unreachable',
    absent: 'Absent', partial: 'Partial', maintenance: 'Maintenance', repair: 'Needs repair', debian: 'Debian',
  }
  if (m.phase !== 'talos') return ['warning', Object.hasOwn(statuses, m.phase) ? statuses[m.phase] : m.phase]
  if (m.ready && m.healthy) return ['success', 'Ready']
  if (m.healthy === false) return ['warning', 'Unhealthy']
  if (m.ready === false) return ['warning', 'Not ready']
  return ['neutral', 'Unknown']
}

function Status({ item }: { item: Machine }) {
  const { state } = useDashboard()
  const [tone, label] = machineStatus(item, observed(state))
  return <span className={'status ' + tone}><span className="dot" />{label}</span>
}

function Memory({ item }: { item: Machine }) {
  const { state } = useDashboard()
  const { allocatableMiB: max, requestedMiB: used } = item
  if (!observed(state) || item.phase !== 'talos' || !max || max <= 0 || used == null || used < 0) {
    return <span className="muted memory-unknown">Unknown</span>
  }
  const text = used.toLocaleString('en-US') + ' / ' + max.toLocaleString('en-US') + ' MiB'
  return <div className="memory">
    <div className="meter-caption"><span>{text}</span><strong>{Math.round(100 * used / max)}%</strong></div>
    <progress max={max} value={used} className={used > max ? 'over' : undefined}
      aria-label={'Memory requests for ' + item.name} aria-valuetext={text} />
  </div>
}

type Resource = Machine | Application

function ResourceName({ item }: { item: Resource }) {
  const application = 'package' in item
  return <div className="resource-name">
    <span className="mini"><Icon name={application ? 'application' : 'machine'} /></span>
    <div className="name-lines">
      <strong>{item.name}</strong>
      <span className="minor">{application ? item.package + ' · ' + item.version : role(item.role)}</span>
    </div>
  </div>
}

function Table({ kind, items }: { kind: Kind; items: Resource[] }) {
  const machine = kind === 'machines'
  const columns = machine ? ['Machine', 'Platform', 'Memory requests', 'Health'] : ['Application', 'Placement', 'Status']
  const row = machine ? 'machine-row' : 'application-row'
  return <div className="resource-table">
    <div className={'column-labels ' + row}>{columns.map(col => <span key={col}>{col}</span>)}</div>
    <ul>{items.map(item => <li key={item.name}>
      <a href={'#' + kind + '/' + encodeURIComponent(item.name)} className={'resource-row ' + row}>
        <ResourceName item={item} />
        {'package' in item
          ? <>
            <span className="placement"><Icon name="machine" />{item.machine || (item.source ? 'Unassigned' : 'Unknown')}</span>
            <Readiness item={item} />
          </>
          : <>
            <span className="arch"><code>{item.arch || '—'}</code><span className="minor">{item.firmware.toUpperCase()}</span></span>
            <Memory item={item} />
            <Status item={item} />
          </>}
        <Icon name="next" extra="muted" />
      </a>
    </li>)}</ul>
  </div>
}

function Empty({ kind }: { kind: Kind }) {
  const machine = kind === 'machines'
  return <div className="empty">
    <span className="outline-icon"><Icon name={machine ? 'machine' : 'application'} /></span>
    <div className="name-lines">
      <strong>No {kind} declared</strong>
      <p className="hint">{machine ? 'Declare a Machine resource in the instance repository.'
        : 'Declare an Application in Git to select a package and version.'}</p>
    </div>
  </div>
}

export function Inventory({ kind }: { kind: Kind }) {
  const { state } = useDashboard()
  const items = state[kind]
  const title = <>{sections[kind][0]}<span className="total">{items.length}</span></>
  const more = items.length > 0 && <a className="link" href={'#' + kind}>View all<Icon name="forward" /></a>
  return <Panel title={title} extra={more}>
    {items.length > 0 ? <Table kind={kind} items={items.slice(0, 5)} /> : <Empty kind={kind} />}
  </Panel>
}

export function Listing({ kind }: { kind: Kind }) {
  const { state } = useDashboard()
  const [search, setSearch] = useState('')
  const machine = kind === 'machines'
  const query = search.trim().toLowerCase()
  const matches = state[kind].filter(item => {
    const values = 'package' in item ? [item.name, item.package, item.version, item.namespace || 'default', item.machine, item.source || '']
      : [item.name, item.hostname, item.address, item.arch, item.firmware, item.role, role(item.role),
        machineStatus(item, observed(state))[1]]
    return values.some(value => value.toLowerCase().includes(query))
  })
  const box = state[kind].length > 0 && <label className="search">
    <Icon name="search" />
    <input type="search" autoComplete="off" placeholder={'Search ' + kind + '…'} aria-label={'Search ' + kind}
      value={search} onChange={event => setSearch(event.currentTarget.value)} />
  </label>
  const title = <>{machine ? 'Inventory' : 'Placements'}<span className="total" aria-live="polite">{matches.length}</span></>
  return <>
    <Heading title={sections[kind][0]} extra={machine ? undefined : <AddButton />}>
      {machine ? <ObservedAt /> : <p className="hint">Desired placement and last reported Application status.</p>}
    </Heading>
    <Panel title={title} extra={box}>
      {!state[kind].length ? <Empty kind={kind} /> : matches.length ? <Table kind={kind} items={matches} />
        : <div className="empty">
          <Icon name="search" /><strong>No matching {kind}</strong>
          <button className="link" onClick={() => setSearch('')}>Clear search</button>
        </div>}
    </Panel>
  </>
}

function MachineDetails({ item, path }: { item: Machine; path: string }) {
  const { state } = useDashboard()
  const applications = state.applications.filter(a => a.machine === item.name)
  const issues = [...state.blockers, ...state.changes].some(f => f.target === item.name)
  const talos = item.phase === 'talos'
  return <>
    <Heading title={item.name} extra={<FileAction path={path} />}>
      <div className="heading-row"><Status item={item} /><ObservedAt /></div>
    </Heading>
    <div className="columns balanced">
      <Panel title="Desired configuration"><Definitions rows={[
        ['Role', role(item.role)], ['Hostname', <code>{item.hostname || '—'}</code>],
        ['Address', <code>{item.address || '—'}</code>], ['Architecture', <code>{item.arch}</code>],
        ['Firmware', item.firmware.toUpperCase()], ['Resource', path ? <code>{path}</code> : 'Protected resource'],
      ]} /></Panel>
      <Panel title="Observed state">
        {observed(state) && item.phase ? <Definitions rows={[
          ['Phase', <code>{item.phase}</code>],
          ['Kubernetes', !talos || item.ready == null ? 'Unknown' : item.ready ? 'Ready' : 'Not ready'],
          ['Talos', !talos || item.healthy == null ? 'Unknown' : item.healthy ? 'Healthy' : 'Unhealthy'],
          ['Memory requests', <Memory item={item} />],
        ]} /> : <div className="card-body"><p className="hint">This machine has no recorded observation.</p></div>}
      </Panel>
    </div>
    <Panel title={<>Placed applications<span className="total">{applications.length}</span></>}>
      {applications.length ? <Table kind="applications" items={applications} />
        : <div className="card-body"><p className="hint">No applications are assigned to this machine.</p></div>}
    </Panel>
    {issues && <a className="link" href="#plan">Review findings for this machine<Icon name="forward" /></a>}
  </>
}

function ApplicationDetails({ item, path }: { item: Application; path: string }) {
  const { state } = useDashboard()
  const machine = state.machines.find(m => m.name === item.machine)
  return <>
    <Heading title={item.name} extra={<FileAction path={path} />}><p className="hint">Application declaration</p></Heading>
    <div className="columns balanced">
      <Panel title="Desired configuration"><Definitions rows={[
        ['Package', <code>{item.package}</code>],
        ['Namespace', item.name === 'chomage' ? 'Platform' : item.namespace || 'default'],
        ['Chart version', <code>{item.version}</code>],
        ['Machine', machine ? <a href={'#machines/' + machine.name} className="link">{item.machine}</a> : item.source ? 'Unassigned' : 'Unknown'],
        ['Resource', path ? <code>{path}</code> : 'Protected resource'],
      ]} /></Panel>
      <Panel title="Observed state"><Definitions rows={[
        ['Application', <Readiness item={item} />],
        ['Reason', recorded(item.observedAt) && item.reason ? <code>{item.reason}</code> : 'Unknown'],
        ['Details', recorded(item.observedAt) && item.message ? item.message : 'No Application observation available'],
        ['Observed', recorded(item.observedAt) ? <Timestamp at={item.observedAt} /> : 'Unknown'],
        ['Flux applied', <Revision value={state.gitops.appliedRevision} />],
        ['Flux reconciler', <Readiness item={state.gitops} />],
        ['Flux observed', recorded(state.gitops.observedAt) ? <Timestamp at={state.gitops.observedAt} /> : 'Unknown'],
      ]} /></Panel>
    </div>
    <Panel title="Assigned machine">
      {machine ? <Table kind="machines" items={[machine]} />
        : <div className="card-body"><p className="hint">No assigned machine in this revision.</p></div>}
    </Panel>
  </>
}

export function Details({ kind, name }: { kind: Kind; name: string }) {
  const { state } = useDashboard()
  const item = state[kind].find(resource => resource.name === name)
  const path = sourceFile(state, kind, name)
  return <>
    <a className="link back" href={'#' + kind}><Icon name="back" />{sections[kind][0]}</a>
    {!item ? <Panel title="Resource unavailable"><div className="card-body">
      <p className="hint">This resource is absent from the current revision.</p>
    </div></Panel>
      : 'package' in item ? <ApplicationDetails item={item} path={path} /> : <MachineDetails item={item} path={path} />}
  </>
}
