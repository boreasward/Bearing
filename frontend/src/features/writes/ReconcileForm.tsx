// 对账: the broker's equity, as web/'s ReconcileForm.
import { useState } from 'react'
import { FormDialog } from './FormDialog'
import { TextField } from './inputs'

export function ReconcileForm({ onClose }: { onClose: () => void }) {
  const [draft, setDraft] = useState({ equity: '', asOf: '', note: '' })
  const set = (key: keyof typeof draft) => (value: string) => setDraft((current) => ({ ...current, [key]: value }))
  const request =
    Number(draft.equity) > 0
      ? {
          path: '/api/reconcile',
          body: { equity: Number(draft.equity), ...(draft.asOf === '' ? {} : { as_of: draft.asOf }), note: draft.note.trim() },
        }
      : null
  return (
    <FormDialog
      kind="reconcile"
      title="对账"
      description="记下券商总资产，系统算出它与账本的差额。"
      confirmTitle="确认对账"
      done="已记录对账"
      request={request}
      onClose={onClose}
    >
      <TextField label="券商总资产" id="reconcile-equity" required numeric value={draft.equity} onChange={set('equity')} />
      <TextField label="截至日期" id="reconcile-asof" type="date" hint="可空，默认当前交易日" value={draft.asOf} onChange={set('asOf')} />
      <TextField label="备注" id="reconcile-note" hint="可空" value={draft.note} onChange={set('note')} />
    </FormDialog>
  )
}
