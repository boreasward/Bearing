import { useMarket } from '@/api/queries'
import { QueryBlock } from '@/components/domain/QueryBlock'
import type { ContextChip } from '@/features/chat/context'
import { MarketCard } from '@/features/market/MarketCard'

export function MarketPane({ onBring }: { onBring?: (chip: ContextChip) => void }) {
  const market = useMarket()
  return (
    <div className="grid gap-3">
      <a className="text-xs text-muted-foreground underline" href="#market">
        打开完整行情 ›
      </a>
      <QueryBlock query={market} emptyMessage="还没有运行记录">
        {market.data && <MarketCard data={market.data} mode="pane" onBring={onBring} />}
      </QueryBlock>
    </div>
  )
}
