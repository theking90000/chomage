import { recorded, type Instance, type Application } from './api'
import { count, Icon, short, Timestamp, useDashboard } from './ui'

type Observation = Pick<Application, 'observedAt' | 'ready'>

function lastReadiness(item: Observation) {
  return recorded(item.observedAt) ? item.ready : undefined
}

export function Readiness({ item }: { item: Observation }) {
  const ready = lastReadiness(item)
  const tone = ready == null ? 'neutral' : ready ? 'success' : 'warning'
  return <span className={'status ' + tone} title={recorded(item.observedAt) ? 'Observed ' + item.observedAt : undefined}>
    <span className="dot" />{ready == null ? 'Unknown' : ready ? 'Ready' : 'Not ready'}
  </span>
}

export function Revision({ value }: { value?: string }) {
  return value ? <code title={value}>{short(value)}</code> : <span className="muted">Unknown</span>
}

// Flux reports its own target. The current main revision is the fallback.
export function fluxTarget({ gitops, revision }: Instance) {
  return gitops.desiredRevision || (gitops.branch === 'main' ? revision : undefined)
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

function Workloads({ applications }: { applications: Application[] }) {
  const ready = applications.filter(app => lastReadiness(app) === true).length
  const failed = applications.filter(app => lastReadiness(app) === false).length
  const unknown = applications.length - ready - failed
  const observations = [failed && failed + ' not ready', unknown && unknown + ' unknown'].filter(Boolean)
  const status = !applications.length ? 'No applications' : unknown === applications.length ? 'Unknown'
    : ready + ' of ' + applications.length + ' ready'
  return <>
    <div className="delivery-value">{status}</div>
    <div className="minor">{!applications.length ? 'No workload declarations' : unknown === applications.length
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
      <span className="stage-heading"><Icon name="application" />Workload health</span>
      <Workloads applications={state.applications} />
    </a>
  </section>
}
