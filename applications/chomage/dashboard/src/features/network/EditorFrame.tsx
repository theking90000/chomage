import { useState, type ReactNode } from 'react'
import { GitCompare, Trash2 } from 'lucide-react'
import { useData } from '@/data'
import { Button, Confirm, Dialog } from '@/ui'

interface EditorFrameProps {
  title: ReactNode
  action?: string
  children: ReactNode
  related?: ReactNode
  leading?: ReactNode
  error?: string
  onSave: () => void
  onClose: () => void
  remove?: { name: string; onConfirm: () => void }
}

export function EditorFrame({
  title,
  action = 'Stage changes',
  children,
  related,
  leading,
  error,
  onSave,
  onClose,
  remove,
}: EditorFrameProps) {
  const { canEdit, snapshot } = useData()
  const [base] = useState(snapshot.revision)
  const stale = snapshot.revision !== base
  const issue = stale
    ? 'The configuration changed while this form was open. Reopen it to review the latest values.'
    : error
  const [confirming, setConfirming] = useState(false)
  const footer = (
    <>
      {issue && (
        <div className="error netValidation" role="alert">
          {issue}
        </div>
      )}
      {canEdit && !stale && remove && (
        <Button icon={Trash2} className="deleteNet" onClick={() => setConfirming(true)}>
          Remove
        </Button>
      )}
      {leading}
      <Button onClick={onClose}>{canEdit ? 'Cancel' : 'Done'}</Button>
      {canEdit && (
        <Button variant="primary" icon={GitCompare} disabled={!!issue} onClick={onSave}>
          {action}
        </Button>
      )}
    </>
  )

  return (
    <Dialog title={title} className="netDialog" onClose={onClose} footer={footer}>
      {!canEdit && (
        <small className="warn">
          {snapshot.account.canEdit
            ? 'Read only while the submission is pending.'
            : 'Read only · Editing requires write access.'}
        </small>
      )}
      <fieldset className="netInner" disabled={!canEdit || stale}>
        {children}
      </fieldset>
      {related}
      {canEdit && !stale && remove && confirming && (
        <Confirm
          action="Remove"
          title="Remove from the plan?"
          onClose={() => setConfirming(false)}
          onConfirm={remove.onConfirm}
        >
          <p>
            Remove {remove.name} from the proposed configuration? Live infrastructure stays unchanged.
          </p>
        </Confirm>
      )}
    </Dialog>
  )
}
