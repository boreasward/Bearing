import { useMarket } from '@/api/queries'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { bringToChat } from '@/features/chat/actions'
import { MarketCard } from './MarketCard'

export function MarketPage() {
  const market = useMarket()
  return (
    <div className="grid gap-5 p-4">
      <PageHeader title="行情" level={1} meta={market.data?.session ?? '还没有运行记录'} />
      <QueryBlock query={market} emptyMessage="还没有运行记录">
        {market.data && <MarketCard data={market.data} mode="full" onBring={bringToChat} />}
      </QueryBlock>
    </div>
  )
}
