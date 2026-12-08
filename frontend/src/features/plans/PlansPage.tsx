// Holdings, plans waiting to enter, and the ended ones (folded). An id in the address opens that plan.
import { ChevronRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import { loadErrorText, planErrorText } from '@/api/errors'
import { usePlan, usePlans, type PlanGroup } from '@/api/queries'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { PageHeader } from '@/components/domain/PageHeader'
import { Section } from '@/components/domain/Section'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { TradeButton } from '@/features/writes/WriteButtons'
import { cn } from '@/lib/utils'
import { PlanCard } from './PlanCard'

const LIVE = ['pending', 'open']

type Query = ReturnType<typeof usePlans>

function Group({ query, emptyText, id }: { query: Query; emptyText: string; id: number | null }) {
  const plans = query.data?.plans ?? []
  const state: BlockState = query.isError ? 'error' : query.isPending ? 'loading' : plans.length ? 'ready' : 'empty'
  return (
    <DataBlock state={state} message={query.isError ? loadErrorText(query.error) : emptyText} skeleton="row" onRetry={() => void query.refetch()}>
      <div className="grid gap-3">
        {plans.map((card) => (
          <PlanCard key={card.plan_id} card={card} expanded={card.plan_id === id} />
        ))}
      </div>
    </DataBlock>
  )
}

export function PlansPage({ id }: { id: number | null }) {
  const queries: Record<PlanGroup, Query> = { holdings: usePlans('holdings'), pending: usePlans('pending'), ended: usePlans('ended') }
  const all = Object.values(queries)
  const found = all.flatMap((q) => q.data?.plans ?? []).find((card) => card.plan_id === id)
  const loading = all.some((q) => q.isPending)
  // a plan outside the lists (an old ended one) is read by itself
  const lookup = usePlan(id !== null && !loading && !found ? id : null)
  const selected = !found && lookup.data?.plan_id === id ? lookup.data : null

  const [endedOpen, setEndedOpen] = useState(false)
  const status = found?.status ?? selected?.status
  useEffect(() => {
    if (status && !LIVE.includes(status)) setEndedOpen(true)
  }, [id, status])

  return (
    <div className="grid gap-4 p-4">
      <PageHeader level={1} title="计划与持仓" />
      <Section title="计划与持仓" level={2}>
        <div className="grid gap-4">
          {id !== null && !found && (
            <DataBlock state={lookup.isError ? 'error' : selected ? 'ready' : 'loading'} message={lookup.isError ? planErrorText(lookup.error) : undefined}>
              {selected && <PlanCard card={selected} expanded />}
            </DataBlock>
          )}
          <section className="grid gap-2" aria-label="持仓">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="text-base font-medium">持仓</h3>
              <TradeButton label="补录持仓" />
            </div>
            <Group query={queries.holdings} emptyText="暂无持仓" id={id} />
          </section>
          <section className="grid gap-2" aria-label="待入场">
            <h3 className="text-base font-medium">待入场</h3>
            <Group query={queries.pending} emptyText="暂无待入场计划" id={id} />
          </section>
          <Collapsible open={endedOpen} onOpenChange={setEndedOpen}>
            <CollapsibleTrigger asChild>
              <Button variant="link" className="text-base">
                <ChevronRight className={cn(endedOpen && 'rotate-90')} aria-hidden />
                已结束
              </Button>
            </CollapsibleTrigger>
            <CollapsibleContent className="pt-1">
              {endedOpen && <Group query={queries.ended} emptyText="暂无已结束计划" id={id} />}
            </CollapsibleContent>
          </Collapsible>
        </div>
      </Section>
    </div>
  )
}
