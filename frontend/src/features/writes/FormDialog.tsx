// A form that writes in two steps: 提交 asks for the preview, the confirmation writes it. A refusal keeps the form.
import type { FormEvent, ReactNode } from 'react'
import { useTwoStepWrite } from '@/api/mutations'
import { reportAction } from '@/features/chat/actions'
import type { WriteKind } from '@/api/queries'
import { ConfirmDialog } from '@/components/domain/ConfirmDialog'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { notify } from '@/components/ui/sonner'

export type WriteRequest = { path: string; body: Record<string, unknown> }

type Props = {
  kind: WriteKind
  title: string
  description: string
  confirmTitle: string
  confirmLabel?: string
  destructive?: boolean
  /** The toast after the write. */
  done: string
  /** null while the input is incomplete: 提交 stays disabled. */
  request: WriteRequest | null
  onClose: () => void
  children: ReactNode
}

export function FormDialog({ kind, title, description, confirmTitle, confirmLabel = '写入', destructive, done, request, onClose, children }: Props) {
  const write = useTwoStepWrite(kind)
  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (request) void write.submit(request.path, request.body)
  }
  const confirm = async () => {
    if (!(await write.confirm())) return
    notify.success(done)
    reportAction(done)
    onClose()
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !write.busy && onClose()}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <form className="grid gap-3" onSubmit={submit}>
          {children}
          {write.error && (
            <Alert variant="danger">
              <AlertDescription>{write.error}</AlertDescription>
            </Alert>
          )}
          <DialogFooter>
            <Button type="submit" variant="primary" busy={write.previewing} disabled={!request}>
              提交
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
      <ConfirmDialog
        open={write.preview !== null}
        onOpenChange={(open) => !open && write.cancel()}
        title={confirmTitle}
        consequence={write.preview ?? ''}
        actionLabel={confirmLabel}
        destructive={destructive}
        busy={write.writing}
        onConfirm={() => void confirm()}
      />
    </Dialog>
  )
}
