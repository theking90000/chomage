import { useState } from 'react'
import { allowedPath, validName, type ConfigFile } from './api'
import { Modal, useDashboard } from './ui'

export function NewResource({ create, close }: {
  create: (file: ConfigFile) => void; close: () => void
}) {
  const { state, changed } = useDashboard()
  const templates = state.applications.filter(item => item.templateSpec)
  const [selected, setSelected] = useState(templates[0]?.name)
  const [name, setName] = useState('')
  const [path, setPath] = useState('')
  const template = templates.find(item => item.name === selected)
  const nameError = !name ? '' : state.applications.some(item => item.name === name)
    ? 'That application already exists.'
    : !validName(name) || name.length > 48
      ? 'Use up to 48 lowercase letters, digits or hyphens, starting with a letter and ending with a letter or digit.' : ''
  const fileError = !path ? '' : !allowedPath(path)
    ? 'Choose a relative .yaml path without hidden folders or navigation segments.'
    : state.files.some(file => file.path === path) ? 'Choose an unused path to preserve the existing file.' : ''
  const disabled = changed || !template?.templateSpec || !path || !name || Boolean(nameError || fileError)

  return <Modal title="New application" close={close}>
    <form className="stack" autoComplete="off" onSubmit={event => {
      event.preventDefault()
      if (disabled || !template?.templateSpec) return
      const spec = template.templateSpec.trimEnd().split('\n').map(line => '  ' + line)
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
      <label className="field">New YAML path
        <input autoCapitalize="none" spellCheck={false} required placeholder="example.yaml"
          aria-describedby="path-error" aria-invalid={Boolean(fileError)} maxLength={1024}
          value={path} onChange={event => setPath(event.currentTarget.value)} />
      </label>
      <div id="path-error" className="error-text" role="alert">{fileError}</div>
      <p className="hint">Choose a filename anywhere in the repository. The draft keeps the approved package and version.
        Review placement, resources and other public settings before committing.</p>
      {changed && <p role="alert">The instance changed. Load the latest revision before creating an application.</p>}
      <div className="actions end">
        <button type="button" className="button" onClick={close}>Cancel</button>
        <button type="submit" className="button primary" disabled={disabled}>Create draft</button>
      </div>
    </form>
  </Modal>
}
