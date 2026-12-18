import { useState } from 'react'
import { resourcePath, validName, type ConfigFile, type Kind } from './api'
import { Modal, useDashboard } from './ui'

const scalar = (name: string) => ['null', 'true', 'false'].includes(name) ? JSON.stringify(name) : name

export function NewResource({ initial, create, close }: {
  initial: Kind; create: (file: ConfigFile) => void; close: () => void
}) {
  const { state } = useDashboard()
  const machines = state.machines.filter(m => m.hostname)
  const [kind, setKind] = useState(initial)
  const [name, setName] = useState('')
  const [placement, setPlacement] = useState(machines[0]?.name ?? '')
  const [role, setRole] = useState(state.machines.length ? 'worker' : 'controlplane')
  const [platform, setPlatform] = useState('amd64/uefi')
  const [message, setMessage] = useState('')
  const service = kind === 'services'
  const native = state.gitops.branch === 'main'
  const path = resourcePath(kind, name || '…')
  const limit = service ? 48 : 63
  const duplicate = state.files.some(f => f.path === path) || state[kind].some(i => i.name === name)
  const error = !name ? '' : duplicate ? 'That resource already exists.'
    : !validName(name) ? 'Start with a lowercase letter. Use lowercase letters, digits or hyphens and end with a letter or digit.'
    : name.length > limit ? 'Use at most ' + limit + ' characters.'
    : service && name.startsWith('chomage-') ? 'The prefix chomage- is reserved.'
    : service && name === 'kustomization' ? 'This name is reserved for generated files.' : ''
  const missing = service && !state.gitops.repository ? 'Configure GitOps in chomage.yaml before adding a service.'
    : service && !machines.length ? 'Add a machine with a verified hostname before creating a service.' : ''
  const disabled = Boolean(!name || error || missing)

  function prepare() {
    const [arch, firmware] = platform.split('/')
    const lines = service ? [
      'apiVersion: chomage.dev/v1', 'kind: Service', 'metadata:', '  name: ' + scalar(name), 'spec:', '  kind: http',
      '  machine: ' + scalar(placement), '  message: ' + JSON.stringify(message.trim() || 'Hello from ' + name),
    ] : [
      'kind: Machine', 'name: ' + scalar(name), 'spec:',
      '  role: ' + role, '  hostname: ' + scalar(name), '  address: replace-with-verified-ip',
      '  arch: ' + arch, '  firmware: ' + firmware, '  identity:',
      '    uuid: replace-with-system-uuid', '    mac: replace-with-active-mac',
      '    disk: /dev/replace-with-whole-disk', '    bytes: 0',
    ]
    create({ path, content: lines.join('\n') + '\n' })
  }

  return <Modal title="New resource" close={close}>
    <form className="stack" autoComplete="off" onSubmit={event => {
      event.preventDefault()
      if (!disabled) prepare()
    }}>
      <label className="field">Resource type
        <select value={kind} onChange={event => setKind(event.currentTarget.value === 'machines' ? 'machines' : 'services')}>
          <option value="machines">Machine</option>
          <option value="services">{native ? 'Service (Kustomize input)' : 'Service'}</option>
        </select>
      </label>
      <div className="field">
        <label htmlFor="resource-name">Resource name</label>
        <input id="resource-name" autoCapitalize="none" spellCheck={false} required data-focus
          aria-describedby="resource-path resource-error" aria-invalid={Boolean(error)} maxLength={limit}
          placeholder={service ? 'welcome' : 'worker-01'} value={name} onChange={event => setName(event.currentTarget.value)} />
        <code id="resource-path" className="path-preview">{path}</code>
        <div id="resource-error" className="error-text" role="alert">{error}</div>
      </div>
      {service ? !missing && <>
        <label className="field">Machine
          <select value={placement} onChange={event => setPlacement(event.currentTarget.value)}>
            {machines.map(m => <option value={m.name} key={m.name}>{m.name}</option>)}
          </select>
        </label>
        <label className="field">Public HTTP message
          <input value={message} maxLength={200} placeholder={'Hello from ' + (name || 'welcome')}
            onChange={event => setMessage(event.currentTarget.value)} />
        </label>
      </> : <>
        <label className="field">Role
          <select value={role} onChange={event => setRole(event.currentTarget.value)}>
            <option value="controlplane">Control plane</option><option value="worker">Worker</option>
          </select>
        </label>
        <label className="field">Platform
          <select value={platform} onChange={event => setPlatform(event.currentTarget.value)}>
            <option value="amd64/uefi">amd64 · UEFI</option><option value="amd64/bios">amd64 · BIOS</option>
            <option value="arm64/uefi">arm64 · UEFI</option>
          </select>
        </label>
      </>}
      <p className="hint">{missing || (service
        ? native ? 'This file is a local Kustomize input. Map its values to a deployment before expecting any workload changes.'
        : 'This creates an internal HTTP service declaration. Keep the message public.'
        : 'Enter the verified address and hardware identity in the draft before validation.')}</p>
      <div className="actions end">
        <button type="button" className="button" onClick={close}>Cancel</button>
        <button type="submit" className="button primary" disabled={disabled}>Create draft</button>
      </div>
    </form>
  </Modal>
}
