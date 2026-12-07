// 记出入金: fields, defaults and checks as web/'s CashFlowForm.
import { useState } from 'react'
import { localMidnightIso } from '@/lib/format'
import { FormDialog } from './FormDialog'
import { ChoiceField, TextField } from './inputs'

const KINDS = { opening: '期初', deposit: '入金', withdrawal: '出金', adjustment: '调整' }

export function CashFlowForm({ onClose }: { onClose: () => void }) {
  const [draft, setDraft] = useState({ kind: 'deposit', amount: '', effectiveAt: '', note: '' })
  const set = (key: keyof typeof draft) => (value: string) => setDraft((current) => ({ ...current, [key]: value }))
  const amount = Number(draft.amount)
  const ready = draft.amount.trim() !== '' && Number.isFinite(amount) && amount !== 0
  const request = ready
    ? {
        path: '/api/cash-flows',
        body: {
          kind: draft.kind,
          amount,
          // the server wants a time zone: the date at local midnight, which is never in the future from Beijing
          ...(draft.effectiveAt === '' ? {} : { effective_at: localMidnightIso(draft.effectiveAt) }),
          note: draft.note.trim(),
        },
      }
    : null
  return (
    <FormDialog
      kind="cash"
      title="记出入金"
      description="期初、入金、出金或调整；同一时间只有一笔有效期初。"
      confirmTitle="确认记出入金"
      done="已记录出入金"
      request={request}
      onClose={onClose}
    >
      <ChoiceField label="类型" id="cash-kind" required value={draft.kind} onChange={set('kind')} options={KINDS} />
      <TextField label="金额" id="cash-amount" required numeric hint="调整可为负数" value={draft.amount} onChange={set('amount')} />
      <TextField label="生效日期" id="cash-at" type="date" hint="可空，默认现在；按本机当天 0 点生效" value={draft.effectiveAt} onChange={set('effectiveAt')} />
      <TextField label="备注" id="cash-note" hint="可空" value={draft.note} onChange={set('note')} />
    </FormDialog>
  )
}
