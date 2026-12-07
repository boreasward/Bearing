// 记成交: fields, defaults and checks as web/'s TradeForm. Mount it to open it; every opening starts afresh.
import { useState } from 'react'
import { newYorkIso, nowInNewYork } from '@/lib/format'
import { FormDialog } from './FormDialog'
import { ChoiceField, TextField } from './inputs'

export type TradePrefill = { ticker?: string; planId?: number | null; shares?: number | string | null; side?: 'buy' | 'sell' }

export function TradeForm({ ticker = '', planId = null, shares = null, side = 'buy', onClose }: TradePrefill & { onClose: () => void }) {
  const [draft, setDraft] = useState(() => {
    const now = nowInNewYork()
    return { ticker, side: side as string, quantity: shares === null ? '' : String(shares), price: '', date: now.date, time: now.time, fee: '', note: '' }
  })
  const set = (key: keyof typeof draft) => (value: string) => setDraft((current) => ({ ...current, [key]: value }))
  // the fee may stay empty (0); NaN and negative numbers are stopped here
  const fee = draft.fee.trim() === '' ? 0 : Number(draft.fee)
  const ready =
    draft.ticker.trim() !== '' &&
    Number(draft.quantity) > 0 &&
    Number(draft.price) > 0 &&
    draft.date !== '' &&
    draft.time !== '' &&
    Number.isFinite(fee) &&
    fee >= 0
  const request = ready
    ? {
        path: '/api/trades',
        body: {
          ticker: draft.ticker.trim(),
          side: draft.side,
          quantity: Number(draft.quantity),
          price: Number(draft.price),
          // New York wall time with the offset of that date
          executed_at: newYorkIso(draft.date, draft.time),
          fee,
          note: draft.note.trim(),
          ...(planId === null ? {} : { plan_id: planId }),
        },
      }
    : null
  return (
    <FormDialog
      kind="trade"
      title="记成交"
      description="记录一笔买入或卖出；买入会关联或补录计划并给出止损单指令。"
      confirmTitle="确认记成交"
      done="已记录成交"
      request={request}
      onClose={onClose}
    >
      <TextField label="股票" id="trade-ticker" required value={draft.ticker} onChange={set('ticker')} />
      <ChoiceField label="方向" id="trade-side" required value={draft.side} onChange={set('side')} options={{ buy: '买入', sell: '卖出' }} />
      <TextField label="股数" id="trade-quantity" required numeric hint="买入时关联到计划的建议股数" value={draft.quantity} onChange={set('quantity')} />
      <TextField label="价格" id="trade-price" required numeric hint="每股成交价" value={draft.price} onChange={set('price')} />
      <TextField label="日期（美东）" id="trade-date" type="date" required hint="成交发生在美股交易所，按美东日期" value={draft.date} onChange={set('date')} />
      <TextField label="时间（美东）" id="trade-time" type="time" required hint="按美东时间" value={draft.time} onChange={set('time')} />
      <TextField label="手续费" id="trade-fee" numeric hint="可空，默认 0" value={draft.fee} onChange={set('fee')} />
      <TextField label="备注" id="trade-note" hint="可空" value={draft.note} onChange={set('note')} />
    </FormDialog>
  )
}
