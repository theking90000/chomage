import { useState } from 'react'
import { validName, type ConfigFile } from './api'
import { Modal, useDashboard } from './ui'

export function NewResource({ create, close }: {
  create: (file: ConfigFile) => void; close: () => void
}) {
  const { state, changed } = useDashboard()
  const templates = state.applications.filter(item => item.templateSpec)
  const [selected, setSelected] = useState(templates[0]?.name)
  const [name, setName] = useState('')
  const [namespace, setNamespace] = useState('')
  const template = templates.find(item => item.name === selected)
  const nameError = !name ? '' : state.applications.some(item => item.name === name)
    ? 'That application already exists.'
    : !validName(name) || name.length > 48
      ? 'Use up to 48 lowercase letters, digits or hyphens, starting with a letter and ending with a letter or digit.' : ''
  const namespaceError = namespace && (!validName(namespace) || namespace.length > 48 || namespace === 'isolated')
    ? 'Choose an ordinary namespace with up to 48 lowercase letters, digits or hyphens.' : ''
  const disabled = changed || !template?.templateSpec || !name || Boolean(nameError || namespaceError)

  return <Modal title="New application" close={close}>
    <form className="stack" autoComplete="off" onSubmit={event => {
      event.preventDefault()
      if (disabled || !template?.templateSpec) return
      const spec = template.templateSpec.trimEnd().split('\n').map(line => '  ' + line)
      if (namespace && namespace !== 'default') spec.unshift('  namespace: ' + JSON.stringify(namespace))
      const path = 'Application/' + name + '.yaml'
      const content = [
        'apiVersion: chomage.dev/v1', 'kind: Application', 'metadata:', '  name: ' + JSON.stringify(name), 'spec:', ...spec, '',
      ].join('\n')
      create({ path, content, documents: [{ kind: 'Application', name }] })
    }}>
      <label className="field">Copy settings from
        <select value={selected} onChange={event => setSelected(event.currentTarget.value)}>
          {templates.map(item => <option value={item.name} key={item.name}>
            {item.name} · {item.package} {item.version}
          </option>)}
        </select>
      </label>
      <label className="field">Application name
        <input autoCapitalize="none" spellCheck={false} required data-focus placeholder="example"
          aria-describedby="name-error" aria-invalid={Boolean(nameError)} maxLength={48}
          value={name} onChange={event => setName(event.currentTarget.value)} />
      </label>
      <div id="name-error" className="error-text" role="alert">{nameError}</div>
      <label className="field">Namespace (optional)
        <input autoCapitalize="none" spellCheck={false} placeholder="default"
          aria-describedby="namespace-error" aria-invalid={Boolean(namespaceError)} maxLength={48}
          value={namespace} onChange={event => setNamespace(event.currentTarget.value)} />
      </label>
      <div id="namespace-error" className="error-text" role="alert">{namespaceError}</div>
      <p className="hint">Applications in a namespace share access to its resources. Leave blank for the default group.
        Named groups require permission and bootstrap before their first deployment.</p>
      {changed && <p role="alert">The instance changed. Load the latest revision before creating an application.</p>}
      <div className="actions end">
        <button type="button" className="button" onClick={close}>Cancel</button>
        <button type="submit" className="button primary" disabled={disabled}>Create draft</button>
      </div>
    </form>
  </Modal>
}
