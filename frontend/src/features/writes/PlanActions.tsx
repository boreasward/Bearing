// The writes on one plan: confirm the stop order, raise the stop, cancel the plan.
import { useState } from 'react'
import { useTwoStepWrite } from '@/api/mutations'
import { reportAction } from '@/features/chat/actions'
import { ConfirmDialog } from '@/components/domain/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { notify } from '@/components/ui/sonner'
import { FormDialog } from './FormDialog'
import { TextField } from './inputs'

type ActionProps = {
  /** The button, the dialog's title and its action button. */
  label: string
  path: string
  body: Record<string, unknown>
  done: string
  destructive?: boolean
}

/** A write with nothing to fill in: the button asks for the preview, the dialog confirms it. */
function ConfirmedAction({ label, path, body, done, destructive }: ActionProps) {
  const write = useTwoStepWrite('planAction', notify.error)
  const confirm = async () => {
    if (!(await write.confirm())) return
    notify.success(done)
    reportAction(done)
  }
  return (
    <>
      <Button size="sm" busy={write.previewing} onClick={() => void write.submit(path, body)}>
        {label}
      </Button>
      <ConfirmDialog
        open={write.preview !== null}
        onOpenChange={(open) => !open && write.cancel()}
        title={label}
        consequence={write.preview ?? ''}
        actionLabel={label}
        destructive={destructive}
        busy={write.writing}
        onConfirm={() => void confirm()}
      />
    </>
  )
}

export function ConfirmStopOrder({ planId, stop }: { planId: number; stop: string }) {
  return <ConfirmedAction label="确认已挂单" path={`/api/plans/${planId}/stop-order`} body={{ price: Number(stop) }} done="已确认挂单" />
}

export function CancelPlan({ planId }: { planId: number }) {
  return <ConfirmedAction label="取消计划" path={`/api/plans/${planId}/cancel`} body={{}} done="已取消计划" destructive />
}

function RaiseStopForm({ planId, onClose }: { planId: number; onClose: () => void }) {
  const [stop, setStop] = useState('')
  return (
    <FormDialog
      kind="planAction"
      title="调高止损"
      description="止损只上调不下调，且需低于最新收盘。"
      confirmTitle="确认调高止损"
      done="已上调止损"
      request={Number(stop) > 0 ? { path: `/api/plans/${planId}/raise-stop`, body: { stop: Number(stop) } } : null}
      onClose={onClose}
    >
      <TextField label="新止损价" id={`raise-${planId}`} required numeric value={stop} onChange={setStop} />
    </FormDialog>
  )
}

export function RaiseStop({ planId }: { planId: number }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        调高止损
      </Button>
      {open && <RaiseStopForm planId={planId} onClose={() => setOpen(false)} />}
    </>
  )
}
