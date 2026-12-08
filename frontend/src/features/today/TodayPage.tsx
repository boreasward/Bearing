// The day: the brief on the left, the account and the market beside it (web/'s TodayView).
import { useState, type ReactNode } from 'react'
import { loadErrorText } from '@/api/errors'
import { useBrief, useBriefs, useMarket, useToday } from '@/api/queries'
import type { Brief } from '@/api/types'
import { DataBlock } from '@/components/domain/DataBlock'
import { Markdown } from '@/components/domain/Markdown'
import { PageCard } from '@/components/domain/PageCard'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { MarketCard } from '@/features/market/MarketCard'
import { AccountStrip } from './AccountStrip'
import { TodayActions } from './TodayActions'

const ORDER = ['summary', 'changes', 'holdings', 'signals', 'watchlist', 'stats', 'unresolved']
const ELSEWHERE = ['actions', 'market', 'account'] // shown by their own blocks
const ABSENT = ['今天还没有简报', '还没有运行记录']

/** The sentence of a stored brief error. */
function reason(error: string | null): string {
  const message = error ?? ''
  if (message === 'no_brief') return '今天还没有简报'
  if (message === 'no_run') return '还没有运行记录'
  return message.includes(': ') ? message.split(': ').slice(1).join(': ') : message
}

const Note = ({ children }: { children: ReactNode }) => <p className="text-sm text-muted-foreground">{children}</p>

export function TodayPage({ session }: { session: string | null }) {
  const [picked, setPicked] = useState<string | null>(null)
  // a new address wins over a brief picked by hand
  const [addressed, setAddressed] = useState(session)
  if (addressed !== session) {
    setAddressed(session)
    setPicked(null)
  }
  const path = addressed !== session ? session : (picked ?? session)
  const today = useToday()
  const briefs = useBriefs()
  const brief = useBrief(path)
  const list = briefs.data?.briefs ?? []
  const current: Brief | null = brief.isSuccess ? brief.data : null
  const error = brief.isError ? loadErrorText(brief.error) : ''
  const absent = brief.isError && ABSENT.includes(error)
  const isLatest = path === null || path === 'latest' || absent || (list.length > 0 && current?.session === list[0].session)

  const sections = current?.sections ?? []
  const byKey = new Map(sections.map((s) => [s.key, s]))
  const visible = [
    ...ORDER.flatMap((key) => (byKey.has(key) ? [byKey.get(key)!] : [])),
    ...sections.filter((s) => !ORDER.includes(s.key) && !ELSEWHERE.includes(s.key)),
  ]
  const actionsSection = byKey.get('actions')
  const marketSection = byKey.get('market')
  const legacy = current !== null && current.sections === undefined && Boolean(current.markdown)

  // the latest market only stands in when there is no brief at all
  const market = useMarket(absent)
  let marketCard: ReactNode
  if (current?.market) marketCard = <MarketCard data={current.market} mode="brief" />
  else if (marketSection)
    marketCard = (
      <PageCard title="行情">
        <Markdown source={marketSection.markdown} />
      </PageCard>
    )
  else if (current)
    marketCard = (
      <PageCard title="行情">
        <Note>这一天没有市场数据</Note>
      </PageCard>
    )
  else if (!absent)
    marketCard = (
      <PageCard title="行情">
        <DataBlock state={brief.isPending ? 'loading' : 'error'} message={error} />
      </PageCard>
    )
  else if (market.data) marketCard = <MarketCard data={market.data} mode="brief" />
  else {
    const marketError = market.isError ? loadErrorText(market.error) : ''
    marketCard = (
      <PageCard title="行情">
        <DataBlock state={market.isPending ? 'loading' : 'empty'} message={marketError || '这一天没有市场数据'} />
      </PageCard>
    )
  }

  // the one shown, or the one asked for while it loads or when it does not exist
  const shown = current?.session ?? (path !== null && path !== 'latest' ? path : '')
  const label = (item: { session: string; status: string }) => `${item.session}${item.status !== 'final' ? '（草稿）' : ''}`
  const listed = list.find((item) => item.session === shown)
  const picker = list.length > 1 && (
    <Select value={shown} onValueChange={setPicked}>
      <SelectTrigger aria-label="选择简报" size="sm">
        <SelectValue placeholder="选择简报">{listed ? label(listed) : shown}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        {list.map((item) => (
          <SelectItem key={item.session} value={item.session}>
            {label(item)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )

  return (
    <div className="grid gap-4 p-4">
      <PageHeader level={1} title="今日" actions={picker || undefined} />
      <div className="@container">
        <div className="grid gap-4 @[880px]:grid-cols-[minmax(0,1fr)_320px] @[880px]:items-start">
          <aside
            aria-label="账户与行情"
            className="grid gap-4 self-start @[560px]:grid-cols-2 @[880px]:sticky @[880px]:top-4 @[880px]:order-2 @[880px]:max-h-[calc(100dvh-6rem)] @[880px]:grid-cols-1 @[880px]:overflow-y-auto"
          >
            <AccountStrip tag={isLatest ? undefined : '最新'} />
            {marketCard}
          </aside>
          <div className="grid min-w-0 content-start gap-4 @[880px]:order-1">
            {brief.isPending ? (
              <DataBlock state="loading" />
            ) : (
              <>
                {current?.status === 'draft' && (
                  <Alert variant="warn">
                    <AlertDescription>二次确认未完成</AlertDescription>
                  </Alert>
                )}
                {current?.status === 'error' ? (
                  <Alert variant="danger">
                    <AlertDescription>{current.lead ?? reason(current.error)}</AlertDescription>
                  </Alert>
                ) : (
                  current?.error && (
                    <Alert variant="danger">
                      <AlertDescription>{reason(current.error)}</AlertDescription>
                    </Alert>
                  )
                )}
                {current && current.status !== 'error' && current.lead && <Note>{current.lead}</Note>}
                {isLatest ? (
                  <QueryBlock query={today} emptyMessage="暂无今日操作">
                    {today.data && <TodayActions actions={today.data.actions} />}
                  </QueryBlock>
                ) : (
                  <PageCard title="今日操作">
                    {actionsSection ? <Markdown source={actionsSection.markdown} /> : <Note>当天没有需要操作的事项</Note>}
                  </PageCard>
                )}
                {legacy ? (
                  <PageCard title="简报">
                    <Markdown source={current.markdown!} />
                  </PageCard>
                ) : current ? (
                  visible.map((section) => (
                    <PageCard key={section.key} title={section.title}>
                      <Markdown source={section.markdown} />
                    </PageCard>
                  ))
                ) : (
                  <PageCard title="简报">
                    <Note>{error}</Note>
                  </PageCard>
                )}
                {current?.footer && <p className="text-xs text-muted-foreground">{current.footer}</p>}
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
