import { recorded, type Instance, type Service } from './api'
import { count, Icon, short, Timestamp, useDashboard } from './ui'

type Observation = Pick<Service, 'observedAt' | 'ready'>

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

// A generated branch can have a different commit graph from the instance.
// Compare the applied revision only to its own target, or to main on main.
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

function Workloads({ services }: { services: Service[] }) {
  const ready = services.filter(service => lastReadiness(service) === true).length
  const failed = services.filter(service => lastReadiness(service) === false).length
  const unknown = services.length - ready - failed
  const observations = [failed && failed + ' not ready', unknown && unknown + ' unknown'].filter(Boolean)
  const status = !services.length ? 'No services' : unknown === services.length ? 'Unknown'
    : ready + ' of ' + services.length + ' ready'
  return <>
    <div className="delivery-value">{status}</div>
    <div className="minor">{!services.length ? 'No workload declarations' : unknown === services.length
      ? 'No readiness observations' : observations.join(' · ') || 'At last observation'}</div>
  </>
}

export function Delivery() {
  const { state } = useDashboard()
  return <section className="delivery card" aria-label="Delivery status">
    <a className="stage" href="#config">
      <span className="stage-heading"><Icon name="revision" />Git desired</span>
      <div className="delivery-value"><Revision value={state.revision} /></div>
      <div className="minor">{count(state.machines.length, 'machine')} · {count(state.services.length, 'service')}</div>
    </a>
    <a className="stage" href="#plan">
      <span className="stage-heading"><Icon name="sync" />Flux applied</span>
      {state.gitops.repository ? <FluxSummary state={state} /> : <>
        <div className="delivery-value">Unconfigured</div>
        <div className="minor">No GitOps source</div>
      </>}
    </a>
    <a className="stage" href="#services">
      <span className="stage-heading"><Icon name="service" />Workload health</span>
      <Workloads services={state.services} />
    </a>
  </section>
}
