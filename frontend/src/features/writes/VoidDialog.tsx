// Voiding one ledger record. The record is kept and marked; only trades and cash flows can be voided.
import { useState } from 'react'
import { FormDialog } from './FormDialog'
import { TextField } from './inputs'

export type VoidTarget = { kind: 'trade' | 'cash_flow'; id: number }

export const VOID_TEXT: Record<VoidTarget['kind'], string> = { trade: '成交', cash_flow: '出入金' }

export function VoidDialog({ target, onClose }: { target: VoidTarget; onClose: () => void }) {
  const [reason, setReason] = useState('')
  return (
    <FormDialog
      kind="void"
      title="作废记录"
      description={`作废${VOID_TEXT[target.kind]}记录 ${target.id}；原记录保留并标为已作废。`}
      confirmTitle="确认作废"
      confirmLabel="作废"
      destructive
      done="已作废"
      request={{ path: '/api/voids', body: { kind: target.kind, target_id: target.id, reason: reason.trim() } }}
      onClose={onClose}
    >
      <TextField label="原因" id="void-reason" hint="可空" value={reason} onChange={setReason} />
    </FormDialog>
  )
}
