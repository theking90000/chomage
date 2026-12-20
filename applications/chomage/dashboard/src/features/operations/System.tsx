import { useSearchParams } from 'react-router'
import { useState } from 'react'
import {
  Clock,
  Eye,
  Fingerprint,
  GitCompare,
  Lock,
  LogOut,
  Server,
  Settings as Cog,
  ShieldCheck,
  User,
  Users,
} from 'lucide-react'
import { useData } from '@/data'
import { Button, Dialog, Empty, Item, Logo, Panel, Status } from '@/ui'
import { RangeSelect, defaultRange } from '@/features/metrics'
import { providersForApp, iconForProvider } from '@/features/resources/integrations'
import { Choice } from '@/features/resources/SettingsControls'
import { appPath } from '@/features/resources/navigation'

export function Integrations() {
  const { apps, snapshot, resources } = useData()
  const items = apps.map((app) => ({
    app,
    connections: providersForApp(snapshot.providers, resources, app.id),
  }))
  return (
    <>
      <div className="title">
        <h1>Integrations</h1>
      </div>
      <Panel title="Providers">
        {snapshot.providers.map((provider) => (
          <Item
            key={provider.type}
            icon={iconForProvider(provider.type)}
            title={provider.name}
            subtitle={
              provider.description +
              ' · ' +
              items.filter((i) => i.connections.includes(provider)).length +
              ' configured apps'
            }
            to={provider.to}
            end={<Status>Connected</Status>}
          />
        ))}
        {!snapshot.providers.length && <Empty>No connected providers.</Empty>}
      </Panel>
      <div className="title">
        <h2>Applications</h2>
      </div>
      <Panel title="Configured services">
        {items.map(({ app, connections }) => (
          <Item
            key={app.id}
            leading={<Logo app={app} />}
            title={app.name}
            subtitle={connections.map((provider) => provider.name).join(' · ') || 'None configured'}
            end={<Cog size={16} className="dim" />}
            to={appPath(app.id, 'integrations')}
          />
        ))}
        {!apps.length && <Empty>No applications installed.</Empty>}
      </Panel>
    </>
  )
}

export function Access({ signOut }: { signOut: () => void }) {
  const { snapshot } = useData()
  const provider = snapshot.providers.find((p) => p.type === 'sso')
  const clients = snapshot.desired.filter((r) => r.kind === 'Application' && r.sso)
  return (
    <>
      <div className="title">
        <h1>Access</h1>
        <Button icon={Lock} onClick={signOut}>
          Preview sign-in
        </Button>
      </div>
      <Panel title="Identity provider">
        {provider ? (
          <Item
            icon={Fingerprint}
            title={provider.name}
            subtitle="OpenID Connect · Authorization code + PKCE"
            to={provider.to}
            end={<Status>Connected</Status>}
          />
        ) : (
          <Empty>No identity provider configured.</Empty>
        )}
      </Panel>
      <div className="title">
        <h2>Role mappings</h2>
      </div>
      <Panel title={(provider?.name ?? 'Identity') + ' groups'}>
        {snapshot.groups.map((group) => (
          <Item
            key={group.name}
            icon={
              group.role === 'Administrator' ? ShieldCheck : group.role === 'Operator' ? Users : Eye
            }
            title={group.name}
            subtitle={group.description}
            end={group.role}
          />
        ))}
        {!snapshot.groups.length && <Empty>No group mappings.</Empty>}
      </Panel>
      <div className="title">
        <h2>Single sign-on</h2>
      </div>
      <Panel title="OIDC clients">
        {clients.map(({ id }) => {
          const app = snapshot.apps.find((a) => a.id === id)
          return (
            <Item
              key={id}
              leading={app && <Logo app={app} />}
              title={app?.name ?? id}
              subtitle={'Client · ' + id}
              end={<Status tone="muted">Declared</Status>}
              to={appPath(id, 'integrations')}
            />
          )
        })}
        {!clients.length && <Empty>No OIDC clients configured.</Empty>}
      </Panel>
    </>
  )
}

export function Account({ close, signOut }: { close: () => void; signOut: () => void }) {
  const { snapshot } = useData()
  const provider = snapshot.providers.find((p) => p.type === 'sso')
  return (
    <Dialog
      title="Account"
      onClose={close}
      footer={
        <Button
          icon={LogOut}
          onClick={() => {
            close()
            signOut()
          }}
        >
          Sign out of demo
        </Button>
      }
    >
      <Panel title={provider ? 'Signed in with ' + provider.name : 'Dashboard session'}>
        <Item icon={User} title={snapshot.account.name} subtitle={snapshot.account.role} />
        <Item icon={ShieldCheck} title="Access and roles" to="/access" onClick={close} />
      </Panel>
      <small>Demo sign-in keeps local changes in this tab.</small>
    </Dialog>
  )
}

function Platform({ close }: { close: () => void }) {
  const { snapshot, resources, stage, count, review } = useData()
  const cluster = resources.find((r) => r.kind === 'Cluster')
  if (!cluster) return null
  const control = (key: 'kube' | 'talos' | 'sync', label: string, options: string[]) => (
    <Choice
      label={label}
      options={options}
      value={cluster[key]}
      modified={snapshot.cluster[key] !== cluster[key]}
      onChange={(value) => stage({ ...cluster, [key]: value })}
    />
  )
  return (
    <Dialog
      title={
        <>
          <Server size={20} />
          {cluster.id}
        </>
      }
      onClose={close}
      footer={
        <>
          <Button onClick={close}>Done</Button>
          <Button
            icon={GitCompare}
            disabled={!count}
            variant="primary"
            onClick={() => {
              close()
              review()
            }}
          >
            Review changes
          </Button>
        </>
      }
    >
      <Panel title="Platform">
        {control('kube', 'Kubernetes version', snapshot.platformOptions.kube)}
        {control('talos', 'Talos version', snapshot.platformOptions.talos)}
        {control('sync', 'Reconciliation interval', snapshot.platformOptions.sync)}
      </Panel>
      <small>Platform edits are illustrative and stay in this tab.</small>
    </Dialog>
  )
}

export function Settings({ account }: { account: () => void }) {
  const { snapshot } = useData()
  const [query, update] = useSearchParams()
  const open = query.has('platform')
  const setOpen = (show: boolean) => update(show ? { platform: '1' } : {})
  const [minutes, setMinutes] = useState(defaultRange)
  return (
    <>
      <div className="title">
        <h1>Settings</h1>
      </div>
      <Panel title="Workspace">
        <Item
          icon={Server}
          title={snapshot.cluster.id}
          subtitle="Kubernetes · Talos"
          onClick={() => setOpen(true)}
        />
        <Item
          icon={User}
          title={snapshot.account.name}
          subtitle={snapshot.account.role}
          onClick={account}
        />
        <Item
          icon={Clock}
          title="Default metrics range"
          subtitle="Saved on this device"
          end={
            <RangeSelect
              label="Default metrics range"
              value={minutes}
              onChange={(value) => {
                setMinutes(value)
                localStorage.setItem('chomage.metrics', String(value))
              }}
            />
          }
        />
      </Panel>
      <div className="title">
        <h2>Data source</h2>
      </div>
      <Panel title="Local preview">
        <div className="inset">
          <p>
            This workspace uses sample data. Your drafts stay in memory and disappear when you reload.
            Nothing is sent to Git or the cluster.
          </p>
        </div>
      </Panel>
      {open && <Platform close={() => setOpen(false)} />}
    </>
  )
}
