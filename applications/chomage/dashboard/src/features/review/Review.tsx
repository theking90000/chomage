import { useState } from 'react'
import { GitBranch, GitCommitHorizontal, GitCompare, RotateCcw } from 'lucide-react'
import { Link } from 'react-router'
import type { Workspace } from '@/app/useWorkspace'
import type { Change } from '@/data/draft'
import type { Session } from '@/data/source'
import { Button, Confirm, Dialog, Empty } from '@/ui'
import { validateNetwork } from '@/features/network/routing'
import { appPath } from '@/features/resources/navigation'
import { editor } from './editor'
import { Patch } from './Patch'

function suggestion(changes: Change[]) {
  const installation = changes.find(
    (c) => !c.before && c.after?.kind === 'Application' && c.after.installation,
  )
  return installation
    ? 'Deploy ' + installation.resource.id
    : 'Update ' + changes.map((c) => c.resource.id).join(', ')
}

export function Review({ workspace, session }: { workspace: Workspace; session: Session }) {
  const { draft, feedback, undo, submit, rebase, busy, accepted, open, data } = workspace
  const { snapshot, canEdit, resources, refreshing } = data
  const changes = Array.from(draft.changes.values())
  const [custom, setMessage] = useState<string>()
  const message = custom ?? suggestion(changes)
  const [discard, setDiscard] = useState<Change>()
  const errors = validateNetwork(resources, snapshot)
  const orphanedSSO = resources
    .filter((r) => r.kind === 'Application')
    .filter(
      (app) =>
        app.installation &&
        app.sso &&
        !resources.some((r) => r.kind === 'HTTPRoute' && r.appId === app.id),
    )
  const stale =
    changes.length > 0 && (snapshot.revision !== draft.base || feedback?.status === 'conflict')
  const close = () => {
    if (!busy) open(undefined)
  }
  const footer =
    !changes.length || accepted || feedback?.status === 'unknown' ? (
      <Button onClick={close}>Done</Button>
    ) : (
      <>
        <label className="msgLabel">
          Commit message <small className="mobile">Demo only</small>
          <input value={message} onChange={(event) => setMessage(event.target.value)} disabled={busy} />
        </label>
        <div className="patchButtons row wrap">
          <small>Simulated commit</small>
          <Button onClick={close} disabled={busy}>
            Keep editing
          </Button>
          {stale ? (
            <Button variant="primary" onClick={rebase} disabled={refreshing}>
              Review latest
            </Button>
          ) : (
            <Button
              variant="primary"
              icon={GitCommitHorizontal}
              onClick={() => submit(message)}
              disabled={
                refreshing || !!orphanedSSO.length || !!errors.length || !message.trim() || !canEdit
              }
            >
              {busy ? 'Submitting…' : 'Commit & deploy'}
            </Button>
          )}
        </div>
      </>
    )
  const preview = session.preview(draft)
  return (
    <Dialog
      className="reviewDialog"
      onClose={close}
      title={
        <>
          <GitCompare size={18} />
          {accepted ? 'Submitted changes' : 'Review changes'}
          <span className="branchTag">
            <GitBranch size={14} />
            {snapshot.branch}
            <span>· {draft.base}</span>
          </span>
        </>
      }
      footer={footer}
    >
      {orphanedSSO.map(({ id, installation }) => (
        <div key={id} role="alert" className="banner error">
          {id} needs a gateway route for single sign-on.
          <Link
            className="link"
            to={
              snapshot.apps.some((a) => a.id === id)
                ? appPath(id, 'integrations')
                : '/applications/add/' + installation?.templateId
            }
            onClick={close}
          >
            Restore routing or disable single sign-on
          </Link>
        </div>
      ))}
      {errors.map((error, i) => (
        <div className="banner error" role="alert" key={i}>
          {error}
          <Link to="/network" onClick={close} className="link">
            Inspect network
          </Link>
        </div>
      ))}
      {changes.length > 0 &&
      feedback &&
      feedback.status !== 'sending' &&
      feedback.status !== 'accepted' ? (
        <div className="banner error" role="alert">
          {feedback.message}
        </div>
      ) : (
        stale && (
          <div className="banner">
            The observed revision changed. Review the latest version before submitting.
          </div>
        )
      )}
      {changes.length ? (
        <Patch
          raw={preview.raw}
          controls={(path) => {
            const file = preview.owners.get(path)
            if (!file || !canEdit) return
            const { change, fields } = file
            const referenced =
              !change.before &&
              change.resource.kind === 'DNSZone' &&
              resources.some((r) => r.kind === 'HTTPRoute' && r.zoneId === change.resource.id)
            return {
              fields,
              undo: change.before && change.after ? (field) => undo(change, field) : undefined,
              actions: (
                <div className="fileTools wrap">
                  {change.after && (
                    <Link className="link" to={editor(file, data.apps)} onClick={close}>
                      Edit resource
                    </Link>
                  )}
                  {referenced && <small>Reassign or discard dependent routes first.</small>}
                  <button className="link" disabled={referenced} onClick={() => setDiscard(change)}>
                    <RotateCcw size={14} />
                    Discard
                  </button>
                </div>
              ),
            }
          }}
        />
      ) : (
        <Empty>No changes to review.</Empty>
      )}
      {discard && (
        <Confirm
          title="Discard resource changes?"
          action="Discard"
          onClose={() => setDiscard(undefined)}
          onConfirm={() => {
            undo(discard)
            setDiscard(undefined)
          }}
        >
          <p>
            Discard all changes for {discard.resource.kind} {discard.resource.id}
            {!discard.before && discard.resource.kind === 'Application' && discard.resource.installation
              ? ' and its new routes'
              : ''}
            ?
          </p>
        </Confirm>
      )}
    </Dialog>
  )
}
