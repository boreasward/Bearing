// One card per kind of tool result, as web/'s view registry has them, with the same actions on them.
import { useState } from 'react'
import type { BriefMarket } from '@/api/types'
import { DataBlock } from '@/components/domain/DataBlock'
import { DataTable } from '@/components/domain/DataTable'
import { ErrorBoundary } from '@/components/domain/ErrorBoundary'
import { MetricValue } from '@/components/domain/MetricValue'
import { PlanLevels } from '@/components/domain/PlanLevels'
import { Section } from '@/components/domain/Section'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { AccountMetrics } from '@/features/account/AccountMetrics'
import { AccountPositions } from '@/features/account/AccountPositions'
import { MarketBody } from '@/features/market/MarketCard'
import { CashFlowButton, ReconcileButton, TradeButton } from '@/features/writes/WriteButtons'
import { num, record, records, text, type Row } from '@/lib/data'
import { CallFrame, type CallMeta } from './CallFrame'
import { FIELD_LABELS, TOOL_LABELS } from './labels'
import { useBring } from './useChatTurn'

type Props = { data: unknown; meta: CallMeta }

function AccountResult({ data, meta }: Props) {
  const bring = useBring()
  const row = record(data)
  const ledger = record(row.ledger)
  const snapshot = record(row.sizing_snapshot)
  return (
    <CallFrame title="账户" data={data} meta={meta}>
      <AccountMetrics data={data} />
      {row.amount != null && (
        <p>
          出入金：
          <MetricValue value={num(row.amount)} currency />
          {` · ${text(row.effective_at)}`}
        </p>
      )}
      {row.equity != null && (
        <p>
          对账总资产：
          <MetricValue value={num(row.equity)} currency />
          {` · ${text(row.as_of)}`}
        </p>
      )}
      {Boolean(ledger.cash_negative) && <p className="text-sm text-warn">现金为负，请核对账本</p>}
      {Array.isArray(ledger.notes) &&
        ledger.notes.map((note, i) => (
          <p key={i} className="text-sm text-muted-foreground">
            {text(note)}
          </p>
        ))}
      <AccountPositions data={data} onBring={(ticker) => bring({ ticker, id: null })} />
      <p className="text-xs text-muted-foreground">{`仓位快照来源：${text(snapshot.source)} · ${text(snapshot.as_of)}`}</p>
      <div className="flex flex-wrap gap-2">
        <CashFlowButton />
        <ReconcileButton />
      </div>
    </CallFrame>
  )
}

function AgendaResult({ data, meta }: Props) {
  const row = record(data)
  return (
    <CallFrame title="待办清单" data={data} meta={meta}>
      {[
        ['holdings', '持仓复查'],
        ['signals', '信号确认'],
      ].map(([key, title]) => (
        <Section key={key} title={title} level={4}>
          {records(row[key]).length ? (
            <ul className="grid gap-1 text-sm">
              {records(row[key]).map((item, i) => (
                <li key={i}>
                  {`${text(item.ticker)} · ${item.done ? '已完成' : '待处理'}${item.plan_id != null ? ` · 计划 #${text(item.plan_id)}` : ''}`}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">无</p>
          )}
        </Section>
      ))}
      <p className="text-xs text-muted-foreground">一句话总结：{row.summary_done ? '已写' : '还没写'}</p>
    </CallFrame>
  )
}

const BAR_KEYS = [
  ['date', '日期'],
  ['open', '开'],
  ['high', '高'],
  ['low', '低'],
  ['close', '收'],
  ['volume', '量'],
]

function BarsResult({ data, meta }: Props) {
  return (
    <CallFrame title="日线" data={data} meta={meta} emptyMessage="没有可用的日线">
      <DataTable
        ariaLabel="日线"
        columns={BAR_KEYS.map(([key, header]) => ({ key, header, align: key === 'date' ? 'left' : 'num', value: (row: Row) => text(row[key]) }))}
        rows={records(data)}
        rowKey={(row) => String(row.date)}
      />
    </CallFrame>
  )
}

function LevelsResult({ data, meta }: Props) {
  const row = record(data)
  const levels = record(row.levels)
  const sources = Array.isArray(row.target_sources) ? row.target_sources.map(String) : []
  const targets = [
    ['第一目标位', levels.target1],
    ['第二目标位', levels.target2],
    ['第三目标位', levels.target3],
  ].filter(([, price]) => num(price) !== null) as [string, unknown][]
  const signals = records(row.signals)
    .map((signal) => text(signal.text))
    .join('、')
  return (
    <CallFrame title="计划价位" data={data} meta={meta}>
      <PlanLevels
        low={num(levels.entry_low)}
        high={num(levels.entry_high)}
        stop={num(levels.stop)}
        target1={num(levels.target1)}
        shares={num(record(row.sizing).shares)}
      />
      {targets.length > 0 && (
        <ul className="grid gap-0.5 text-sm" aria-label="目标位">
          {targets.map(([name, price], i) => (
            <li key={name}>
              {name} <MetricValue value={num(price)} currency />
              {sources[i] && <span className="text-xs text-muted-foreground"> {sources[i]}</span>}
            </li>
          ))}
        </ul>
      )}
      {Boolean(row.short) && (
        <p className="text-sm text-warn">
          钱不够，差 <MetricValue value={num(row.short_amount)} currency />
        </p>
      )}
      {signals && <p className="text-xs text-muted-foreground">信号：{signals}</p>}
      <p className="text-sm">
        ATR <MetricValue value={num(row.atr)} />
        {` · 口径 ${text(row.levels_source ?? 'host')} · 参考价 `}
        <MetricValue value={num(row.ref_price)} currency />
      </p>
      <p className="text-xs text-muted-foreground">{`${text(row.session)} · 有效至 ${text(row.valid_until)}`}</p>
    </CallFrame>
  )
}

/** The plan a row is, if it names both its ticker and its number. */
function planSubject(row: Row) {
  const id = num(row.id ?? row.plan_id)
  return typeof row.ticker === 'string' && id !== null ? { ticker: row.ticker, id } : null
}

function PlansResult({ data, meta }: Props) {
  const bring = useBring()
  const outer = record(data)
  const rows = Array.isArray(data) ? records(data) : Array.isArray(outer.plans) ? records(outer.plans) : [record(outer.plan ?? data)]
  const only = rows.length === 1 ? rows[0] : null
  return (
    <CallFrame title="计划快照" data={data} meta={meta} subject={only && planSubject(only)}>
      <DataBlock state={rows.length ? 'ready' : 'empty'} message="没有符合条件的计划">
        {rows.map((row, i) => {
          const id = num(row.id ?? row.plan_id)
          return (
            <section key={i} className="grid gap-2">
              <h4 className="flex flex-wrap items-center gap-2 font-serif font-semibold">
                {text(row.ticker)}
                {(Boolean(row.status) || meta.tool === 'get_positions') && <StatusPill domain="plan" value={String(row.status ?? 'open')} />}
              </h4>
              <PlanLevels
                low={num(row.entry_low)}
                high={num(row.entry_high)}
                stop={num(row.stop)}
                target1={num(row.target1)}
                shares={num(row.shares)}
              />
              {(num(row.target2) !== null || num(row.target3) !== null) && (
                <p className="text-xs text-muted-foreground">
                  T2 <MetricValue value={num(row.target2)} currency /> · T3 <MetricValue value={num(row.target3)} currency />
                  {row.stage ? ` · 已到第 ${text(row.stage)} 个目标位` : ''}
                </p>
              )}
              {row.quantity != null && (
                <p className="text-sm">
                  {`持仓 ${text(row.quantity)} 股 · 成本 `}
                  <MetricValue value={num(row.avg_cost)} currency />
                </p>
              )}
              <p className="text-xs text-muted-foreground">{`有效期 ${text(row.valid_from)} 至 ${text(row.valid_until)}`}</p>
              <p className="text-sm">{text(row.thesis)}</p>
              {id !== null && (
                <div className="flex flex-wrap items-center gap-2">
                  <a className="text-sm underline" href={`#plans/${id}`}>
                    打开计划
                  </a>
                  <TradeButton ticker={String(row.ticker ?? '')} planId={id} shares={num(row.shares ?? row.quantity)} />
                  {rows.length > 1 && (
                    <Button size="sm" variant="ghost" onClick={() => bring({ ticker: String(row.ticker), id })}>
                      就这个继续问
                    </Button>
                  )}
                </div>
              )}
            </section>
          )
        })}
      </DataBlock>
    </CallFrame>
  )
}

function TradeResult({ data, meta }: Props) {
  const row = record(data)
  const trade = record(row.trade)
  const plan = record(row.plan)
  const stop = record(row.stop_order)
  const side = trade.side === 'buy' ? '买入' : trade.side === 'sell' ? '卖出' : '没算'
  return (
    <CallFrame
      title="成交记录"
      data={data}
      meta={meta}
      subject={typeof trade.ticker === 'string' ? { ticker: trade.ticker, id: num(trade.plan_id) } : null}
    >
      <p className="text-sm">
        {`${text(trade.ticker)} · ${side} ${text(trade.quantity)} 股 @ `}
        <MetricValue value={num(trade.price)} currency />
      </p>
      <p className="text-sm">
        计划变化：
        {plan.id ? (
          <a className="underline" href={`#plans/${String(plan.id)}`}>
            计划 #{text(plan.id)}
          </a>
        ) : (
          '没算'
        )}
      </p>
      <PlanLevels low={num(plan.entry_low)} high={num(plan.entry_high)} stop={num(plan.stop)} target1={num(plan.target1)} />
      <p className="text-sm">
        {`止损挂单：${text(stop.quantity)} 股 @ `}
        <MetricValue value={num(stop.price)} currency />
      </p>
      <p className="text-sm">平仓结果：{text(row.outcome)}</p>
    </CallFrame>
  )
}

function NoteResult({ data, meta }: Props) {
  const row = record(data)
  const plan = record(row.plan)
  return (
    <CallFrame
      title="记录"
      data={data}
      meta={{ ...meta, write: meta.write ?? 'written' }}
      subject={typeof plan.ticker === 'string' ? { ticker: plan.ticker, id: num(plan.id) } : null}
    >
      <p className="text-sm whitespace-pre-wrap">{text(row.summary ?? row.reasons ?? record(row.review).reasons)}</p>
    </CallFrame>
  )
}

function MarketResult({ data, meta }: Props) {
  const market = record(data) as unknown as BriefMarket
  return (
    <CallFrame
      title="市场温度"
      data={data}
      meta={meta}
      calcVersion={market.calc_version}
      badges={market.label ? <StatusPill domain="regime" value={market.label} /> : null}
    >
      <MarketBody data={market} mode="tool" />
    </CallFrame>
  )
}

/** Anything else: a flat object as a list, a list of objects as a table, otherwise the JSON itself. */
function GenericResult({ data, meta }: Props) {
  const [expanded, setExpanded] = useState(false)
  const title = TOOL_LABELS[meta.tool] ?? meta.tool
  const flat = data !== null && !Array.isArray(data) && typeof data === 'object' && Object.values(record(data)).every((v) => v === null || typeof v !== 'object')
  const table = Array.isArray(data) && data.every((v) => v !== null && typeof v === 'object' && !Array.isArray(v))
  const rows = records(data).map((row, index) => ({ ...row, __row: index }) as Row)
  const keys = [...new Set(records(data).flatMap((row) => Object.keys(row)))]
  const lines = (JSON.stringify(data, null, 2) ?? '没算').split('\n')
  return (
    <CallFrame title={title} data={data} meta={meta}>
      {flat ? (
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
          {Object.entries(record(data)).map(([key, value]) => (
            <div key={key} className="contents">
              <dt className={FIELD_LABELS[key] ? 'text-muted-foreground' : 'font-mono text-muted-foreground'}>{FIELD_LABELS[key] ?? key}</dt>
              <dd className="break-all">{text(value)}</dd>
            </div>
          ))}
        </dl>
      ) : table ? (
        <>
          <DataTable
            ariaLabel={title}
            columns={keys.slice(0, 8).map((key) => ({ key, header: FIELD_LABELS[key] ?? key, value: (row: Row) => text(row[key]) }))}
            rows={rows}
            rowKey={(row) => Number(row.__row)}
          />
          {keys.length > 8 && <p className="text-xs text-muted-foreground">还有 {keys.length - 8} 列</p>}
        </>
      ) : (
        <>
          <pre className="overflow-x-auto font-mono text-xs break-all whitespace-pre-wrap">{(expanded ? lines : lines.slice(0, 40)).join('\n')}</pre>
          {lines.length > 40 && (
            <Button size="sm" variant="ghost" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
              {expanded ? '收起' : '展开'}
            </Button>
          )}
        </>
      )}
    </CallFrame>
  )
}

const CARDS: Record<string, (props: Props) => React.ReactNode> = {
  get_account: AccountResult,
  record_cash_flow: AccountResult,
  record_equity: AccountResult,
  get_agenda: AgendaResult,
  get_price_bars: BarsResult,
  compute_plan_levels: LevelsResult,
  cancel_plan: PlansResult,
  confirm_stop_order: PlansResult,
  get_plans: PlansResult,
  get_positions: PlansResult,
  raise_stop: PlansResult,
  save_plan: PlansResult,
  record_trade: TradeResult,
  save_holding_review: NoteResult,
  save_summary: NoteResult,
  save_verdict: NoteResult,
  get_market: MarketResult,
}

export function ResultCard(props: Props) {
  const Card = CARDS[props.meta.tool] ?? GenericResult
  return (
    <ErrorBoundary resetKey={props.meta.ref}>
      <Card {...props} />
    </ErrorBoundary>
  )
}
