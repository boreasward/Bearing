// The watchlist on the left, the picked stock's checkup on the right, the signal scores under the list.
import { useSignalStats, useWatch, useWatchlist } from '@/api/queries'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Section } from '@/components/domain/Section'
import { cn } from '@/lib/utils'
import { CheckupCard } from './CheckupCard'
import { SignalStats } from './SignalStats'
import { WatchList } from './WatchList'

export function WatchPage({ ticker }: { ticker: string | null }) {
  const list = useWatchlist()
  const stats = useSignalStats()
  const detail = useWatch(ticker)
  return (
    <div className="grid gap-4 p-4">
      <PageHeader level={1} title="关注" />
      <div className="@container">
        <div className="grid gap-4 @[880px]:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] @[880px]:items-start">
          <div className="grid min-w-0 gap-4 @[880px]:order-1">
            <QueryBlock query={list} emptyMessage="还没有关注名单">
              {list.data && <WatchList items={list.data.items} cap={list.data.cap} selected={ticker} />}
            </QueryBlock>
            <Section title="信号计分" level={3} description="只算上线后实际出现的信号；不足 10 次不能当结论。">
              <QueryBlock query={stats} emptyMessage="还没有信号记录">
                {stats.data && <SignalStats kinds={stats.data.kinds} />}
              </QueryBlock>
            </Section>
          </div>
          <section className={cn('min-w-0 @[880px]:order-2', ticker && 'order-first')} aria-label="单只体检">
            {ticker ? (
              <QueryBlock key={ticker} query={detail} emptyMessage="没有这只股票的体检">
                {detail.data && <CheckupCard detail={detail.data} />}
              </QueryBlock>
            ) : (
              <p className="text-sm text-muted-foreground">从左边选一只股票，看它的体检。</p>
            )}
          </section>
        </div>
      </div>
    </div>
  )
}
