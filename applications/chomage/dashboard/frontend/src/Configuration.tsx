import { useMemo, useRef, useState } from 'react'
import { canEdit, commit, errorText, fileLink, validate, type ConfigFile, type Plan } from './api'
import { diff } from './diff'
import { Findings } from './Overview'
import { AddButton, count, Heading, Icon, Modal, Panel, short, useDashboard } from './ui'

interface EditorControls {
  change: (draft: ConfigFile | null) => void
  discard: () => void
  onSaving: (saving: boolean) => void
  onCommitted: (revision: string) => void
}

interface FileProps extends EditorControls {
  file: ConfigFile
  original?: string
}

function FileList({ active, draft }: { active: string; draft: ConfigFile | null }) {
  const { state } = useDashboard()
  const files = state.files.map(f => f.path)
  if (draft && !files.includes(draft.path)) files.push(draft.path)
  files.sort()
  const folderOf = (path: string) => path.slice(0, path.lastIndexOf('/') + 1)
  const folders = [...new Set(files.map(folderOf))]
  return <>
    <label className="mobile-files">
      <Icon name="file" />
      <select aria-label="Configuration file" value={active} onChange={event => {
        location.hash = fileLink(event.currentTarget.value)
      }}>
        {!files.includes(active) && <option value={active}>Choose a file</option>}
        {files.map(path => <option value={path} key={path}>{path}</option>)}
      </select>
    </label>
    <aside className="card explorer">
      <div className="card-heading"><h2>Files</h2></div>
      <nav className="files" aria-label="Configuration files">
        {folders.map(folder => {
          const entries = files.filter(path => folderOf(path) === folder)
          return <div key={folder}>
            {folder && <h3>{folder}</h3>}
            {entries.map(path => <a key={path} href={fileLink(path)} className="file"
              title={path} aria-current={path === active ? 'page' : undefined}>
              <Icon name="file" /><span>{path.slice(folder.length)}</span>
            </a>)}
          </div>
        })}
      </nav>
    </aside>
  </>
}

interface ReviewProps extends Pick<FileProps, 'file' | 'original' | 'onSaving' | 'onCommitted'> {
  plan: Plan
  close: () => void
}

function Review({ file, original, plan, close, onSaving, onCommitted }: ReviewProps) {
  const { state, changed } = useDashboard()
  const [message, setMessage] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const changes = useMemo(() => diff(original ?? '', file.content), [original, file.content])

  async function submit() {
    if (saving || changed || !message.trim() || !canEdit(state)) return
    setSaving(true)
    onSaving(true)
    setError('')
    try {
      const revision = await commit(state, file, message.trim())
      onCommitted(revision)
    } catch (e) {
      setError(errorText(e))
    } finally {
      setSaving(false)
      onSaving(false)
    }
  }

  return <Modal title="Review changes" wide close={close} busy={saving}>
    <form className="stack" autoComplete="off" onSubmit={event => { event.preventDefault(); void submit() }}>
      <div className="review-identity">
        <code>{file.path}</code><span className="minor">Base <code>{short(state.revision)}</code></span>
      </div>
      <pre className="diff" tabIndex={0} aria-label="Proposed line changes">
        {changes.map(({ type, text }, i) => <span className={type} key={i}>{text}</span>)}
      </pre>
      {plan.blockers.length > 0 && <div className="review-findings">
        <h3>Blockers</h3><Findings list={plan.blockers} warning />
      </div>}
      {plan.changes.length > 0 && <div className="review-findings">
        <h3>Proposed changes</h3><Findings list={plan.changes} />
      </div>}
      <label className="field">Commit message
        <input data-focus maxLength={120} required autoComplete="off" placeholder="Describe the intended change"
          value={message} disabled={saving} onChange={event => setMessage(event.currentTarget.value)} />
      </label>
      <div className="note">
        <Icon name="info" />
        <p>{state.push ? 'This commits and pushes this file to the instance repository. '
          : 'This creates a local commit in the instance checkout. '}
          {state.push && state.gitops.branch === 'main' && 'Flux can apply changes to watched workloads automatically. '}
          Run <code>bootstrap</code> separately to reconcile host changes.</p>
      </div>
      <div className="error-text" role="alert">{changed ? 'The instance changed. Return to the editor to review the latest revision.' : error}</div>
      <div className="actions end">
        <button type="button" className="button" onClick={close} disabled={saving}>Back to editor</button>
        <button type="submit" className="button primary" disabled={saving || changed || !message.trim()}>
          <Icon name="revision" />{saving ? 'Committing…' : state.push ? 'Commit and push' : 'Commit changes'}
        </button>
      </div>
    </form>
  </Modal>
}

type Validation = { status: 'pending' } | { status: 'valid'; plan: Plan } | { status: 'error'; error: string }

function Feedback({ result, dirty }: { result?: Validation; dirty: boolean }) {
  if (!result) return null
  if (result.status === 'pending') return <div className="feedback neutral"><Icon name="clock" />Validating this file with the instance…</div>
  if (result.status === 'error') return <div className="feedback warning"><Icon name="warning" />{result.error}</div>
  const blockers = result.plan.blockers.length
  return <div className={'feedback ' + (blockers ? 'warning' : 'success')}>
    <Icon name={blockers ? 'warning' : 'check'} />
    Configuration valid. {blockers ? 'Review ' + count(blockers, 'blocker') + ' before reconciliation.'
      : dirty ? 'Review the changes to create a commit.' : 'No edits to commit.'}
  </div>
}

function Editor({ file, original, change, discard, onSaving, onCommitted }: FileProps) {
  const { state, copy, changed } = useDashboard()
  const editable = canEdit(state)
  const dirty = file.content !== original
  const numbers = useRef<HTMLPreElement>(null)
  const generation = useRef(0)
  const [result, setResult] = useState<Validation>()
  const [review, setReview] = useState(false)
  const pending = result?.status === 'pending'
  const valid = result?.status === 'valid'
  const lineCount = Math.min(file.content.split('\n', 30_000).length, 30_000)
  const lines = useMemo(() => Array.from({ length: lineCount }, (_, i) => i + 1).join('\n'), [lineCount])

  function update(value: string) {
    const content = original?.includes('\r\n') ? value.replaceAll('\n', '\r\n') : value
    generation.current++
    setResult(undefined)
    change(content === original ? null : { ...file, content })
  }

  async function check() {
    if (!editable || changed || pending || !file.content.trim()) return
    const id = ++generation.current
    setResult({ status: 'pending' })
    try {
      const plan = await validate(state, file)
      if (id === generation.current) setResult({ status: 'valid', plan })
    } catch (e) {
      if (id === generation.current) setResult({ status: 'error', error: errorText(e) })
    }
  }

  return <section className="card editor" aria-label="Configuration editor">
    <div className="editor-head">
      <Icon name="file" /><code>{file.path}</code>
      <span className={'status ' + (changed ? 'warning' : valid ? 'success' : dirty ? 'pending' : 'neutral')}>
        {changed ? 'Outdated' : !editable ? 'Read only' : valid ? 'Validated' : dirty ? 'Draft' : 'Committed'}
      </span>
      <button className="icon-button" title="Copy file" aria-label="Copy file" onClick={() => copy(file.content)}>
        <Icon name="copy" />
      </button>
    </div>
    {file.documents && file.documents.length > 1 && <div className="stream-resources" aria-label="Resources in this file">
      {file.documents.map(doc => <span key={doc.kind + '/' + doc.name}>{doc.kind} <strong>{doc.name}</strong></span>)}
    </div>}
    <div className="editor-body">
      <pre ref={numbers} className="numbers" aria-hidden="true">{lines}</pre>
      <textarea className="source" aria-label="YAML configuration" readOnly={!editable} autoComplete="off"
        autoCapitalize="none" autoCorrect="off" spellCheck={false} wrap="off" value={file.content}
        onScroll={event => { if (numbers.current) numbers.current.scrollTop = event.currentTarget.scrollTop }}
        onChange={event => update(event.currentTarget.value)}
        onKeyDown={event => {
          if (editable && (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') {
            event.preventDefault()
            void check()
          }
        }} />
    </div>
    <div role="status">{!changed && <Feedback result={result} dirty={dirty} />}</div>
    {editable && <div className="editor-actions">
      <p className="hint">Use secret references only. Validate before committing.</p>
      <div className="actions">
        {dirty && <button className="button quiet" onClick={discard}>Discard</button>}
        <button className="button" disabled={changed || pending || !file.content.trim()} onClick={check}>Validate</button>
        <button className="button primary" disabled={changed || !dirty || !valid} onClick={() => setReview(true)}>
          Review changes<Icon name="forward" />
        </button>
      </div>
    </div>}
    {review && valid && dirty && <Review file={file} original={original} plan={result.plan}
      close={() => setReview(false)} onSaving={onSaving} onCommitted={onCommitted} />}
  </section>
}

interface ConfigurationProps extends EditorControls {
  selected: string
  draft: ConfigFile | null
}

export function Configuration({ selected, draft, ...controls }: ConfigurationProps) {
  const { state } = useDashboard()
  const path = selected || draft?.path || state.cluster.source || state.files[0]?.path || ''
  const original = state.files.find(f => f.path === path)
  const file = draft?.path === path ? draft : original
  return <>
    <Heading title="Configuration" extra={<AddButton />}>
      {state.revision ? <div className="revision-note"><Icon name="revision" />Source revision <code>{short(state.revision)}</code></div>
        : <p className="hint">No source revision recorded.</p>}
    </Heading>
    <div className="workspace">
      <FileList active={path} draft={draft} />
      {file ? <Editor key={path} {...controls} file={file} original={original?.content} />
        : <Panel title="File unavailable"><div className="card-body">
          <p className="hint">{state.files.length ? 'Choose a file from the current revision.' : 'No public YAML files are available. Protected documents stay in Git.'}</p>
        </div></Panel>}
    </div>
  </>
}
