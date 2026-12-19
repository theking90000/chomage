import { type ReactNode, useLayoutEffect, useId, useRef } from 'react'
import { X } from 'lucide-react'
import { Button, IconButton } from './controls'

interface DialogProps {
  title: ReactNode
  children: ReactNode
  onClose: () => void
  footer?: ReactNode
  className?: string
}

export function Dialog({ title, children, onClose, footer, className }: DialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useLayoutEffect(() => {
    const dialog = ref.current
    if (!dialog) return
    dialog.showModal()
    dialog.querySelector<HTMLElement>('[data-focus]')?.focus()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      ref={ref}
      aria-labelledby={id}
      className={className}
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose()
      }}
    >
      <div className="head">
        <h2 className="row" id={id}>
          {title}
        </h2>
        <IconButton icon={X} label="Close" onClick={onClose} />
      </div>
      <div className="dialogBody stack">{children}</div>
      {footer && <div className="dialogFoot row">{footer}</div>}
    </dialog>
  )
}

export function Confirm({
  title,
  onClose,
  children,
  onConfirm,
  action,
}: Pick<DialogProps, 'onClose' | 'children' | 'title'> & { onConfirm: () => void; action: string }) {
  return (
    <Dialog
      title={title}
      onClose={onClose}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="danger" onClick={onConfirm}>
            {action}
          </Button>
        </>
      }
    >
      {children}
    </Dialog>
  )
}
