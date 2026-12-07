// The watchlist in the order the API gives it.
import type { WatchItem } from '@/api/types'
import { TonePill } from '@/components/domain/TonePill'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { cn } from '@/lib/utils'
import { STATUS_TEXT, nearestText, todayTone, trendTone } from '@/lib/watch-tone'

const subline = (item: WatchItem) => [item.industry, item.role === 'holding' ? '持仓' : null].filter(Boolean).join(' · ')

export function WatchList({ items, cap, selected }: { items: WatchItem[]; cap: number; selected: string | null }) {
  return (
    <section className="grid gap-2" aria-label="关注名单">
      <h2 className="font-serif text-base font-semibold">{`关注名单 · ${items.length} / ${cap}`}</h2>
      {items.length === 0 ? (
        <p className="text-sm text-muted-foreground">关注名单是空的：在对话里让助手把股票加进关注名单。</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>股票</TableHead>
              <TableHead>趋势</TableHead>
              <TableHead>今天</TableHead>
              <TableHead>离最近关键价位</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((item) => (
              <TableRow key={item.ticker} aria-current={selected === item.ticker ? 'true' : undefined} className={cn(selected === item.ticker && 'bg-muted')}>
                <TableCell className="align-top">
                  <a className="font-medium underline-offset-2 hover:underline" href={`#watch/${encodeURIComponent(item.ticker)}`}>
                    {item.ticker}
                  </a>
                  {subline(item) && <div className="text-xs text-muted-foreground">{subline(item)}</div>}
                </TableCell>
                <TableCell className="align-top">
                  <TonePill tone={trendTone(item.trend)} text={item.trend_text} />
                  {item.status === 'no_bar' && <div className="mt-1 text-xs text-muted-foreground">{STATUS_TEXT.no_bar}</div>}
                </TableCell>
                <TableCell className="align-top whitespace-normal">
                  {item.today.kind === 'none' ? (
                    <span className="text-xs text-muted-foreground">无信号</span>
                  ) : (
                    <TonePill tone={todayTone(item.today.kind)} text={item.today.text ?? ''} />
                  )}
                </TableCell>
                <TableCell className="align-top text-xs">
                  {item.status !== 'ok' || (!item.nearest.above && !item.nearest.below) ? (
                    <span className="text-muted-foreground">没算</span>
                  ) : (
                    <>
                      {item.nearest.above && <div>{nearestText('above', item.nearest.above)}</div>}
                      {item.nearest.below && <div className="text-muted-foreground">{nearestText('below', item.nearest.below)}</div>}
                    </>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </section>
  )
}
