// A button that opens one of the forms.
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { CashFlowForm } from './CashFlowForm'
import { ReconcileForm } from './ReconcileForm'
import { TradeForm, type TradePrefill } from './TradeForm'

function Opener({ label, form }: { label: string; form: (close: () => void) => React.ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button size="sm" onClick={() => setOpen(true)}>
        {label}
      </Button>
      {open && form(() => setOpen(false))}
    </>
  )
}

export const TradeButton = ({ label = '记成交', ...prefill }: TradePrefill & { label?: string }) => (
  <Opener label={label} form={(close) => <TradeForm {...prefill} onClose={close} />} />
)
export const CashFlowButton = () => <Opener label="记出入金" form={(close) => <CashFlowForm onClose={close} />} />
export const ReconcileButton = () => <Opener label="对账" form={(close) => <ReconcileForm onClose={close} />} />
