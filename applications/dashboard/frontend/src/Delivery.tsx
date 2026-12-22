import { recorded, type Instance, type Application } from './api'
import { count, Icon, short, Timestamp, useDashboard } from './ui'

function applicationState(item: Application) {
  return recorded(item.observedAt) && item.state && ['Ready', 'Blocked', 'Failed', 'Progressing'].includes(item.state)
    ? item.state : 'Unknown'
}

export function Readiness({ item }: { item: Application | Instance['gitops'] }) {
  const label = 'package' in item ? applicationState(item)
    : !recorded(item.observedAt) || item.ready == null ? 'Unknown' : item.ready ? 'Ready' : 'Not ready'
  const tone = label === 'Ready' ? 'success' : label === 'Progressing' ? 'pending' : label === 'Unknown' ? 'neutral' : 'warning'
  return <span className={'status ' + tone} title={recorded(item.observedAt) ? 'Observed ' + item.observedAt : undefined}>
    <span className="dot" />{label}
  </span>
}

export function Revision({ value }: { value?: string }) {
  return value ? <code title={value}>{short(value)}</code> : <span className="muted">Unknown</span>
}

export function fluxTarget({ gitops, revision }: Instance) {
  return gitops.branch === 'main' ? revision : gitops.desiredRevision
}

function FluxSummary({ state }: { state: Instance }) {
  const { gitops } = state
  const applied = gitops.appliedRevision
  const target = fluxTarget(state)
  const comparison = applied && target && recorded(gitops.observedAt)
  return <>
    <div className="delivery-value"><Revision value={applied} /><Readiness item={gitops} /></div>
    <div className="minor">
      {comparison ? target === applied ? 'Matches target' : <strong className="mismatch">Target <Revision value={target} /> differs</strong>
        : recorded(gitops.observedAt) ? 'Observed' : 'No Flux observation'}
      {recorded(gitops.observedAt) && <> · <Timestamp at={gitops.observedAt} /></>}
    </div>
  </>
}

function Applications({ applications }: { applications: Application[] }) {
  const states = applications.map(applicationState)
  const ready = states.filter(state => state === 'Ready').length
  const observations = ['Blocked', 'Failed', 'Progressing', 'Unknown'].flatMap(label => {
    const n = states.filter(state => state === label).length
    return n ? [n + ' ' + label.toLowerCase()] : []
  })
  const observed = applications.some(app => recorded(app.observedAt))
  const status = !applications.length ? 'No applications' : !observed ? 'Unknown'
    : ready + ' of ' + applications.length + ' ready'
  return <>
    <div className="delivery-value">{status}</div>
    <div className="minor">{!applications.length ? 'No declarations' : !observed
      ? 'No readiness observations' : observations.join(' · ') || 'At last observation'}</div>
  </>
}

export function Delivery() {
  const { state } = useDashboard()
  return <section className="delivery card" aria-label="Delivery status">
    <a className="stage" href="#config">
      <span className="stage-heading"><Icon name="revision" />Git desired</span>
      <div className="delivery-value"><Revision value={state.revision} /></div>
      <div className="minor">{count(state.machines.length, 'machine')} · {count(state.applications.length, 'application')}</div>
    </a>
    <a className="stage" href="#plan">
      <span className="stage-heading"><Icon name="sync" />Flux applied</span>
      {state.gitops.repository ? <FluxSummary state={state} /> : <>
        <div className="delivery-value">Unconfigured</div>
        <div className="minor">No GitOps source</div>
      </>}
    </a>
    <a className="stage" href="#applications">
      <span className="stage-heading"><Icon name="application" />Application status</span>
      <Applications applications={state.applications} />
    </a>
  </section>
}
