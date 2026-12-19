import type { ReactNode } from 'react'
import {
  Activity,
  Database,
  Globe,
  HardDrive,
  Layers,
  Lock,
  SlidersHorizontal,
  type LucideIcon,
} from 'lucide-react'
import { Field, Status, Switch } from '@/ui'
import { useData, type Application, type Template } from '@/data'
import { hasGatewayProvider } from '@/features/network/routing'
import { SetupRoutes } from '@/features/network/SetupRoutes'
import { maxTagLength } from '@/features/resources/deployment'
import type { Setup } from './setup'

function Section({
  icon: Icon,
  label,
  children,
}: {
  icon: LucideIcon
  label: string
  children: ReactNode
}) {
  return (
    <section className="panel setupBox">
      <div className="row">
        <Icon size={19} className="purp" />
        <h2>{label}</h2>
      </div>
      {children}
    </section>
  )
}

interface FormProps {
  template: Template
  setup: Setup
  app: Application
  update: (patch: Partial<Setup>) => void
}
export function Form({ template: t, setup: s, app, update }: FormProps) {
  const { canEdit, snapshot } = useData()
  const backups = snapshot.providers.find((p) => p.type === 'backups')
  const sso = snapshot.providers.find((p) => p.type === 'sso')
  const metrics = snapshot.providers.find((p) => p.type === 'metrics')
  const hasGateway = hasGatewayProvider(snapshot)
  function toggle(
    key: 'feature' | 'backups' | 'sso' | 'metrics',
    label: string,
    hint?: string,
    disabled = false,
  ) {
    return (
      <label className="controlRow">
        <span className="grow">
          {label}
          {hint && <small>{hint}</small>}
        </span>
        <Switch
          disabled={disabled}
          label={label}
          checked={s[key]}
          onChange={(value) => update({ [key]: value })}
        />
      </label>
    )
  }
  const database = snapshot.apps.find((a) => a.name === t.database)
  const groups = snapshot.groups.map((group) => group.name)
  return (
    <fieldset className="stack setupFields" disabled={!canEdit}>
      <Section icon={SlidersHorizontal} label="Configuration">
        <div className="inputPair">
          <Field label="App name">
            <input
              value={s.name}
              maxLength={48}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              onChange={(event) => update({ name: event.target.value })}
            />
          </Field>
          <Field label="Namespace">
            <input
              value={s.namespace}
              maxLength={63}
              autoCapitalize="off"
              onChange={(event) => update({ namespace: event.target.value })}
            />
          </Field>
          <Field label="Image tag">
            <input
              value={s.version}
              maxLength={maxTagLength}
              spellCheck={false}
              onChange={(event) => update({ version: event.target.value })}
            />
          </Field>
          <Field label={t.policy}>
            <select value={s.policy} onChange={(event) => update({ policy: event.target.value })}>
              {t.choices.map((option) => (
                <option key={option}>{option}</option>
              ))}
            </select>
          </Field>
        </div>
        {toggle('feature', t.feature)}
        {t.database && (
          <div className="providerLine">
            <Database size={18} />
            <span>
              {t.database}
              <small>Dedicated database on the existing service</small>
            </span>
            {database?.actual?.phase === 'ready' ? (
              <Status>Available</Status>
            ) : (
              <Status tone="orange">Required</Status>
            )}
          </div>
        )}
      </Section>
      <Section icon={HardDrive} label="Storage & backups">
        <div className="inputPair">
          <Field label="Volume size (GiB)">
            <input
              type="number"
              min={1}
              max={4096}
              value={s.size}
              onChange={(event) => update({ size: event.target.value })}
            />
          </Field>
          <Field label="Storage class">
            <select
              value={s.storageClass}
              onChange={(event) => update({ storageClass: event.target.value })}
            >
              <option>Replicated</option>
              <option>Local SSD</option>
            </select>
          </Field>
        </div>
        {toggle(
          'backups',
          'Scheduled backups',
          backups
            ? [backups.name, backups.schedule].filter(Boolean).join(' · ')
            : 'Backup provider unavailable',
          !backups,
        )}
        {s.backups && (
          <div className="inputPair">
            <Field label="Keep snapshots for">
              <select
                value={s.retention}
                onChange={(event) => update({ retention: Number(event.target.value) })}
              >
                {[7, 14, 30, 90].map((days) => (
                  <option key={days} value={days}>
                    {days} days
                  </option>
                ))}
              </select>
            </Field>
          </div>
        )}
      </Section>
      <Section icon={Globe} label="Ingress & access">
        {t.access !== 'Internal' && (
          <div className="exposure" role="group" aria-label="Service access">
            <button type="button" aria-pressed={!s.gateway} onClick={() => update({ gateway: false })}>
              <Lock size={16} />
              Cluster only
            </button>
            <button
              type="button"
              disabled={!hasGateway}
              aria-pressed={s.gateway}
              onClick={() => update({ gateway: true })}
            >
              <Globe size={16} />
              Gateway
            </button>
          </div>
        )}
        {s.gateway ? (
          <>
            <SetupRoutes app={app} routes={s.routes} onChange={(routes) => update({ routes })} />
            {toggle(
              'sso',
              'Single sign-on',
              !sso
                ? 'Identity provider unavailable'
                : sso.name +
                    (t.access === 'Proxy'
                      ? ' via an OAuth2 Proxy sidecar'
                      : ' · Native OpenID Connect'),
              !sso,
            )}
            {s.sso ? (
              <div className="inputPair">
                <Field label="Allowed group">
                  <select value={s.group} onChange={(event) => update({ group: event.target.value })}>
                    {!groups.length && <option value="">No groups available</option>}
                    {groups.map((name) => (
                      <option key={name}>{name}</option>
                    ))}
                  </select>
                </Field>
              </div>
            ) : (
              <p className="caution">The gateway will rely on the app’s own authentication.</p>
            )}
          </>
        ) : app.sso ? (
          <div className="banner error" role="alert">
            Single sign-on needs a gateway route. Restore Gateway above or
            <button type="button" className="link" onClick={() => update({ sso: false })}>
              Disable single sign-on
            </button>
          </div>
        ) : (
          <p className="locked">
            <Lock size={17} />
            Only workloads inside this cluster can reach the service.{' '}
            {!hasGateway && t.access !== 'Internal' && 'No gateway provider is available.'}
          </p>
        )}
      </Section>
      <Section icon={Activity} label="Monitoring">
        {toggle(
          'metrics',
          'Collect metrics',
          !metrics
            ? 'Metrics provider unavailable'
            : metrics.name +
                (t.exporter ? ' · Adds the ' + t.exporter + ' sidecar' : ' · Native metrics endpoint'),
          !metrics,
        )}
        {s.metrics && t.exporter && (
          <div className="providerLine">
            <Layers size={17} />
            <span>
              {t.exporter}
              <small>Included with metric collection</small>
            </span>
            <Status>Sidecar</Status>
          </div>
        )}
      </Section>
    </fieldset>
  )
}
