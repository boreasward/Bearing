import { loadErrorText } from '@/api/errors'
import { useToday } from '@/api/queries'
import { DataBlock } from '@/components/domain/DataBlock'
import { MetricValue } from '@/components/domain/MetricValue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { CashFlowButton, ReconcileButton } from '@/features/writes/WriteButtons'

/** Cash, equity and the two profit figures, always as of now. */
export function AccountStrip({ tag }: { tag?: string }) {
  const today = useToday()
  const account = today.data?.account
  const metrics = account
    ? [
        { label: '现金', value: account.cash, tone: 'none' as const },
        { label: '总资产', value: account.equity, tone: 'none' as const },
        { label: '浮动盈亏', value: account.unrealized_pnl, tone: 'updown' as const },
        { label: '已实现盈亏', value: account.realized_pnl, tone: 'updown' as const },
      ]
    : []
  return (
    <Card role="region" aria-label="账户">
      <CardHeader>
        <CardTitle>
          账户
          {tag && <span className="ml-2 text-xs font-normal text-muted-foreground">{tag}</span>}
        </CardTitle>
      </CardHeader>
      <CardContent className="grid gap-2">
        <DataBlock
          state={account ? 'ready' : today.isError ? 'error' : 'loading'}
          message={today.isError ? loadErrorText(today.error) : undefined}
          skeleton="row"
          onRetry={() => void today.refetch()}
        >
          {account && (
            <>
              <dl className="grid grid-cols-2 gap-x-4 gap-y-2">
                {metrics.map((metric) => (
                  <div key={metric.label} className="grid gap-0.5">
                    <dt className="text-xs text-muted-foreground">{metric.label}</dt>
                    <dd>
                      <MetricValue raw={metric.value} currency tone={metric.tone} />
                    </dd>
                  </div>
                ))}
              </dl>
              {(account.cash_negative || account.notes.length > 0) && (
                <Alert variant="warn">
                  <AlertDescription>{account.notes.join('；') || '现金为负'}</AlertDescription>
                </Alert>
              )}
            </>
          )}
        </DataBlock>
      </CardContent>
      <CardFooter className="flex flex-wrap gap-2">
        <CashFlowButton />
        <ReconcileButton />
      </CardFooter>
    </Card>
  )
}
