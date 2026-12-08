// One stock's checkup: conclusion, key levels with their source, the buy plan, background and signal scores.
import type { CheckupLevel, WatchDetail } from '@/api/types'
import { PageCard } from '@/components/domain/PageCard'
import { StatusPill } from '@/components/domain/StatusPill'
import { TonePill } from '@/components/domain/TonePill'
import { BringButton } from '@/features/chat/BringButton'
import { PlanTargets } from '@/features/plans/PlanTargets'
import { moneyText } from '@/lib/format'
import { STATUS_TEXT, pctText, planNotes, trendTone } from '@/lib/watch-tone'
import { PastSignals } from './PastSignals'
import { SignalStats } from './SignalStats'

const BUY_KINDS = ['pullback_end', 'range_breakout', 'oversold_base']
const TIER_TEXT: Record<string, string> = { favorable: '有利', neutral: '中性', unfavorable: '不利', insufficient: '样本不足' }
const wholePct = (ratio: string | null) => (ratio === null ? '没算' : `${Math.round(Number(ratio) * 100)}%`)

function Level({ level }: { level: CheckupLevel }) {
  return (
    <li className="grid grid-cols-[5.5rem_1fr] gap-x-2">
      <span className="text-right tabular-nums">{moneyText(level.price)}</span>{' '}
      <span>{`${level.text}${level.date ? ` · ${level.date}` : ''}`}</span>
    </li>
  )
}

const Muted = ({ children }: { children: string }) => <p className="text-sm text-muted-foreground">{children}</p>
const Term = ({ children }: { children: string }) => <dt className="text-muted-foreground">{children}</dt>

function Valuation({ pe }: { pe: WatchDetail['checkup']['background']['pe'] }) {
  if (pe.status === 'ok') {
    const range = pe.position !== null ? `，处在自己近一年区间（${pe.low}–${pe.high}）的 ${wholePct(pe.position)} 位置` : ''
    return <dd>{`PE ${pe.pe}${range}`}</dd>
  }
  return <dd>{pe.status === 'loss' ? '亏损，无 PE' : '无数据'}</dd>
}

function Earnings({ earnings }: { earnings: WatchDetail['checkup']['background']['earnings'] }) {
  const until = earnings.sessions_to
  const away = until === null ? '' : until === 0 ? '（今天）' : `（${until} 个交易日后）`
  const gap = earnings.last_gap
  return (
    <dd className="grid gap-0.5">
      <span>{earnings.next_date ? `下次财报 ${earnings.next_date}${away}` : '没有已知的财报日'}</span>
      {earnings.growth.slice(0, 1).map((row) => (
        <span key={row.period}>{`${row.period} 营收同比 ${pctText(row.revenue_yoy, true)}，利润同比 ${pctText(row.net_income_yoy, true)}`}</span>
      ))}
      {gap && <span>{`上次财报（${gap.date}）后跳空${gap.direction === 'up' ? '上涨' : '下跌'} ${pctText(gap.pct)}`}</span>}
    </dd>
  )
}

export function CheckupCard({ detail }: { detail: WatchDetail }) {
  const { checkup, item, plan } = detail
  const bg = checkup.background
  const hasBuySignal = checkup.signals.some((signal) => BUY_KINDS.includes(signal.kind))
  const above = [...checkup.levels.above].reverse() // far to near, then the close
  const subline = [item.industry, item.chain_note, checkup.role === 'holding' ? '持仓' : null].filter(Boolean).join(' · ')
  return (
    <div className="grid gap-3">
      <header className="grid gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="font-serif text-xl font-semibold">{checkup.ticker}</h2>
          <TonePill tone={trendTone(checkup.trend)} text={checkup.trend_text} />
          <BringButton ticker={checkup.ticker} />
        </div>
        {subline && <p className="text-xs text-muted-foreground">{subline}</p>}
        <p className="text-xs text-muted-foreground">
          {`${checkup.session}${checkup.close ? ` · 收盘 ${moneyText(checkup.close)}` : ''}${checkup.atr ? ` · ATR ${checkup.atr}` : ''}`}
        </p>
      </header>

      <PageCard title="结论">
        <div className="flex flex-wrap items-center gap-2">
          {checkup.status !== 'ok' && <TonePill tone="warn" text={STATUS_TEXT[checkup.status]} />}
          {checkup.signals.map((signal, i) => (
            <TonePill key={i} tone={BUY_KINDS.includes(signal.kind) ? 'info' : 'warn'} text={signal.text} />
          ))}
        </div>
        <ul className="grid gap-1 text-sm">
          {checkup.reasons.map((reason, i) => (
            <li key={i}>{reason}</li>
          ))}
        </ul>
        {item.thesis && <p className="text-xs text-muted-foreground">关注理由：{item.thesis}</p>}
      </PageCard>

      {checkup.status === 'ok' && (
        <PageCard title="关键价位">
          <ul className="grid gap-0.5 text-sm">
            {above.map((level, i) => (
              <Level key={i} level={level} />
            ))}
            <li className="my-1 grid grid-cols-[5.5rem_1fr] gap-x-2 border-y border-dashed border-border py-1 font-semibold">
              <span className="text-right tabular-nums">{moneyText(checkup.close)}</span> <span>今天收盘</span>
            </li>
            {checkup.levels.below.map((level, i) => (
              <Level key={i} level={level} />
            ))}
          </ul>
        </PageCard>
      )}

      <PageCard title="买入计划">
        {plan ? (
          <>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <StatusPill domain="plan" value={plan.status} />
              {plan.signal_kind_texts.length > 0 && (
                <span className="text-xs text-muted-foreground">信号：{plan.signal_kind_texts.join('、')}</span>
              )}
            </div>
            <dl className="grid grid-cols-[5.5rem_1fr] gap-x-2 gap-y-0.5 text-sm">
              <Term>入场区间</Term>
              <dd className="tabular-nums">{`${moneyText(plan.levels.entry_low)}–${moneyText(plan.levels.entry_high)}`}</dd>
              <Term>止损</Term>
              <dd className="tabular-nums">{moneyText(plan.levels.stop)}</dd>
              <Term>目标位</Term>
              <dd>
                <PlanTargets levels={plan.levels} sources={plan.target_sources} stage={plan.stage} />
              </dd>
              <Term>股数</Term>
              <dd>{plan.shares ? `${plan.shares} 股` : '没算'}</dd>
              {plan.valid_until && (
                <>
                  <Term>有效至</Term>
                  <dd>{plan.valid_until}</dd>
                </>
              )}
            </dl>
            {plan.short && <p className="text-sm text-warn">钱不够，差 {moneyText(plan.short_amount)}</p>}
            {planNotes(plan).map((note, i) => (
              <p key={i} className="text-xs text-muted-foreground">
                {note}
              </p>
            ))}
            <div>
              <a className="text-sm underline" href={`#plans/${plan.plan_id}`}>
                打开计划
              </a>
            </div>
          </>
        ) : hasBuySignal ? (
          <Muted>今天有买入信号，还没有计划：要等二次确认，价位与股数由系统按规则算。</Muted>
        ) : (
          <Muted>今天没有买入信号，不出计划。</Muted>
        )}
      </PageCard>

      <PageCard title="背景" tag="不触发买卖">
        <dl className="grid grid-cols-[5.5rem_1fr] gap-x-2 gap-y-1 text-sm">
          <Term>估值</Term>
          <Valuation pe={bg.pe} />
          <Term>财报</Term>
          <Earnings earnings={bg.earnings} />
          <Term>行业</Term>
          <dd>
            {bg.industry.group
              ? `${bg.industry.group}（${TIER_TEXT[bg.industry.tier] ?? bg.industry.tier}）：相对大盘，近 20 日 ${pctText(bg.industry.rs20, true)}，近 60 日 ${pctText(bg.industry.rs60, true)}`
              : '没有行业数据'}
          </dd>
        </dl>
      </PageCard>

      <PastSignals ticker={checkup.ticker} />

      <PageCard title="该信号的计分">
        {detail.stats.length ? <SignalStats kinds={detail.stats} /> : <Muted>今天没有信号，没有计分可看。</Muted>}
      </PageCard>
    </div>
  )
}
