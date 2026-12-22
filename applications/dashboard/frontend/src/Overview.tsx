import { canCreate, observed, recorded, type Finding, type Instance } from './api'
import { Delivery, fluxTarget, Readiness, Revision } from './Delivery'
import { Inventory } from './Resources'
import { AddButton, count, Definitions, FileAction, Heading, Icon, ObservedAt, Panel, Timestamp, useDashboard } from './ui'

function Platform() {
  const { state } = useDashboard()
  const versions = [['talos', 'Talos Linux'], ['kubernetes', 'Kubernetes'], ['flux', 'Flux']] as const
  return <Panel title="Desired versions" extra={<FileAction path={state.cluster.source || ''} small />}>
    <ul className="versions">{versions.map(([key, title]) => {
      const glyph = key === 'flux' ? 'sync' : key
      return <li key={key}>
        <span className={'mini ' + glyph}><Icon name={glyph} /></span>
        {title}<code>{state.cluster[key] || '—'}</code>
      </li>
    })}</ul>
  </Panel>
}

function GitOps() {
  const { state: { gitops } } = useDashboard()
  return <Panel title="GitOps source" extra={<Icon name="branch" extra="muted" />} className="gitops">
    {gitops.repository ? <Definitions rows={[
      ['Repository', <code>{gitops.repository}</code>],
      ['Tracking branch', <code>{gitops.branch || '—'}</code>],
      ['Sync namespace', <code>{gitops.syncNamespace || '—'}</code>],
      ['Workload namespace', <code>{gitops.workloadNamespace || '—'}</code>],
    ]} /> : <div className="card-body"><p className="hint">No GitOps repository is configured.</p></div>}
  </Panel>
}

function summary(state: Instance) {
  if (state.blockers.length) return ['warning', 'warning', 'Reconciliation blocked', state.blockers[0].reason] as const
  if (state.changes.length) return ['pending', 'plan', 'Changes proposed', state.changes[0].reason] as const
  if (observed(state)) return ['success', 'check', 'No planned changes', 'The last infrastructure plan contained no blockers or changes.'] as const
  return ['neutral', 'clock', 'Awaiting observation', 'Git defines the desired state. Machine health and drift are unknown.'] as const
}

function Banner({ expanded = false }: { expanded?: boolean }) {
  const { state } = useDashboard()
  const [tone, glyph, title, description] = summary(state)
  return <section className={'banner ' + tone}>
    <span className="status-symbol"><Icon name={glyph} /></span>
    <div className="banner-text"><h2>{title}</h2><p className="hint">{description}</p></div>
    {tone !== 'neutral' && <div className="plan-counts">
      <span>{count(state.blockers.length, 'blocker')}</span>
      <span>{count(state.changes.length, 'change')}</span>
    </div>}
    {!expanded && <a className="button" href="#plan">View plan<Icon name="forward" /></a>}
  </section>
}

export function Findings({ list, warning }: { list: Finding[]; warning?: boolean }) {
  return <ul className="findings">{list.map((item, index) => <li key={index}>
    <span className={'mini ' + (warning ? 'warning' : 'pending')}><Icon name={warning ? 'warning' : 'plan'} /></span>
    <div className="finding">
      <div className="heading-row"><strong>{item.target}</strong><code>{item.code}</code></div>
      <p className="hint">{item.reason}</p>
    </div>
  </li>)}</ul>
}

export function Reconciliation() {
  const { state } = useDashboard()
  const { blockers, changes, gitops } = state
  const action = <a className="button primary" href="#config"><Icon name="config" />Configuration</a>
  return <>
    <Heading title="Reconciliation" extra={action}><ObservedAt /></Heading>
    <Banner expanded />
    {blockers.length > 0 && <Panel title="Blockers"><Findings list={blockers} warning /></Panel>}
    {changes.length > 0 && <Panel title="Proposed changes"><Findings list={changes} /></Panel>}
    {gitops.repository && <div className="columns balanced">
      <GitOps />
      <Panel title="Flux reconciliation"><Definitions rows={[
        ['Desired revision', <Revision value={fluxTarget(state)} />],
        ['Fetched revision', <Revision value={gitops.desiredRevision} />],
        ['Applied revision', <Revision value={gitops.appliedRevision} />],
        ['Reconciler', <Readiness item={gitops} />],
        ['Last observation', recorded(gitops.observedAt) ? <Timestamp at={gitops.observedAt} /> : 'Unknown'],
      ]} /></Panel>
    </div>}
    <div className="note">
      <Icon name="info" />
      <p>Run <code>chomage --plan</code> from the instance checkout for a fresh plan, then <code>chomage</code> to reconcile authorized changes.</p>
    </div>
  </>
}

export function Overview() {
  const { state } = useDashboard()
  const button = canCreate(state) ? <AddButton /> : <a className="button primary" href="#config"><Icon name="file" />Browse files</a>
  return <>
    <Heading title="Infrastructure overview" extra={button}><ObservedAt /></Heading>
    <Delivery />
    <Banner />
    <div className="columns">
      <div className="panels"><Inventory kind="machines" /><Inventory kind="applications" /></div>
      <div className="panels"><Platform /><GitOps /></div>
    </div>
  </>
}
