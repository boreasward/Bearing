import { useRef, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'

type Props = {
  open: boolean
  /** Called with false when the user dismisses; the caller closes it itself after the action succeeded. */
  onOpenChange: (open: boolean) => void
  title: string
  /** One sentence: what happens when the user confirms. */
  consequence: string
  /** The action's name, never a generic 确定. */
  actionLabel: string
  destructive?: boolean
  busy?: boolean
  /** Disables the action button only (a required field in `children` is still empty). */
  confirmDisabled?: boolean
  onConfirm: () => void
  children?: ReactNode
}

/** The step every irreversible action goes through. */
export function ConfirmDialog({ open, onOpenChange, title, consequence, actionLabel, destructive, busy, confirmDisabled, onConfirm, children }: Props) {
  const cancel = useRef<HTMLButtonElement>(null)
  const opener = useRef<HTMLElement | null>(null)
  // While the request is in flight the dialog stays put.
  const change = (next: boolean) => {
    if (!busy) onOpenChange(next)
  }
  return (
    <Dialog open={open} onOpenChange={change}>
      <DialogContent
        showCloseButton={false}
        onOpenAutoFocus={(event) => {
          // remember who had focus, and put the safe choice first
          const active = document.activeElement
          opener.current = active instanceof HTMLElement && active !== document.body ? active : null
          if (busy) return
          event.preventDefault()
          cancel.current?.focus()
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          opener.current?.focus()
          opener.current = null
        }}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{consequence}</DialogDescription>
        </DialogHeader>
        {children}
        <DialogFooter>
          <Button ref={cancel} disabled={busy} onClick={() => change(false)}>
            取消
          </Button>
          <Button variant={destructive ? 'destructive' : 'primary'} busy={busy} disabled={confirmDisabled} onClick={onConfirm}>
            {actionLabel}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
