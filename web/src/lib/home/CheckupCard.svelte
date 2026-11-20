<script lang="ts">
  import { Button } from '$lib/ui/button/index'
  import StatusPill from '$lib/ui/domain/StatusPill.svelte'
  import TonePill from '$lib/ui/domain/TonePill.svelte'
  import { moneyText } from '$lib/format'
  import { bringToChat } from '$lib/views/context'
  import PageCard from '$lib/views/PageCard.svelte'
  import * as Table from '$lib/ui/table/index'
  import DataBlock from '$lib/ui/domain/DataBlock.svelte'
  import { createResource } from '$lib/stores/resource.svelte'
  import PlanTargets from './PlanTargets.svelte'
  import SignalStats from './SignalStats.svelte'
  import { plain } from './backtest-text'
  import type { BacktestHistory, WatchDetail } from './types'
  import { STATUS_TEXT, pctText, planNotes, trendTone } from './watch-tone'

  // 单只股票的体检（v3.5 spec §5.9）：结论与理由、关键价位（每个都标来源）、买入计划、背景、该信号的计分。
  // 页面只读：价位与股数都由系统按规则算，这里没有任何输入框。
  let { detail }: { detail: WatchDetail } = $props()

  const checkup = $derived(detail.checkup)
  const item = $derived(detail.item)
  const plan = $derived(detail.plan)
  const bg = $derived(checkup.background)
  const BUY_KINDS = ['pullback_end', 'range_breakout', 'oversold_base']
  const hasBuySignal = $derived(checkup.signals.some(signal => BUY_KINDS.includes(signal.kind)))
  const above = $derived([...checkup.levels.above].reverse()) // 由远到近，收盘在最后
  const subline = $derived([item.industry, item.chain_note, checkup.role === 'holding' ? '持仓' : null].filter(Boolean).join(' · '))

  // 这只股票自己的历史信号（v3.6 spec §5.8）：只列出来，不给胜率或平均值；一只股票的样本太少，算出来的数字没有意义。
  const history = createResource<BacktestHistory>(() => `/api/backtest/history?ticker=${encodeURIComponent(checkup.ticker)}`)
  const past = $derived(history.data)
  const pastRows = $derived(past?.status === 'ok' ? (past.rows ?? []) : [])

  const TIER_TEXT: Record<string, string> = { favorable: '有利', neutral: '中性', unfavorable: '不利', insufficient: '样本不足' }
  const wholePct = (ratio: string | null) => (ratio === null ? '没算' : `${Math.round(Number(ratio) * 100)}%`)
</script>

<div class="grid gap-3">
  <header class="grid gap-1">
    <div class="flex flex-wrap items-center gap-2">
      <h2 class="font-serif text-xl font-semibold">{checkup.ticker}</h2>
      <TonePill tone={trendTone(checkup.trend)} text={checkup.trend_text} />
      <Button size="sm" variant="ghost" onclick={() => bringToChat({ kind: 'ticker', ticker: checkup.ticker, id: null })}>带进对话</Button>
    </div>
    {#if subline}<p class="text-xs text-muted-foreground">{subline}</p>{/if}
    <p class="text-xs text-muted-foreground">
      {checkup.session}{#if checkup.close} · 收盘 {moneyText(checkup.close)}{/if}{#if checkup.atr} · ATR {checkup.atr}{/if}
    </p>
  </header>

  <PageCard title="结论">
    <div class="flex flex-wrap items-center gap-2">
      {#if checkup.status !== 'ok'}<TonePill tone="warn" text={STATUS_TEXT[checkup.status]} />{/if}
      {#each checkup.signals as signal, index (index)}
        <TonePill tone={BUY_KINDS.includes(signal.kind) ? 'info' : 'warn'} text={signal.text} />
      {/each}
    </div>
    <ul class="grid gap-1 text-sm">
      {#each checkup.reasons as reason, index (index)}<li>{reason}</li>{/each}
    </ul>
    {#if item.thesis}<p class="text-xs text-muted-foreground">关注理由：{item.thesis}</p>{/if}
  </PageCard>

  {#if checkup.status === 'ok'}
    <PageCard title="关键价位">
      <ul class="grid gap-0.5 text-sm">
        {#each above as level, index (index)}
          <li class="grid grid-cols-[5.5rem_1fr] gap-x-2">
            <span class="text-right tabular-nums">{moneyText(level.price)}</span>{' '}
            <span>{level.text}{#if level.date}{' · '}{level.date}{/if}</span>
          </li>
        {/each}
        <li class="my-1 grid grid-cols-[5.5rem_1fr] gap-x-2 border-y border-dashed border-border py-1 font-semibold">
          <span class="text-right tabular-nums">{moneyText(checkup.close)}</span>{' '}
          <span>今天收盘</span>
        </li>
        {#each checkup.levels.below as level, index (index)}
          <li class="grid grid-cols-[5.5rem_1fr] gap-x-2">
            <span class="text-right tabular-nums">{moneyText(level.price)}</span>{' '}
            <span>{level.text}{#if level.date}{' · '}{level.date}{/if}</span>
          </li>
        {/each}
      </ul>
    </PageCard>
  {/if}

  <PageCard title="买入计划">
    {#if plan}
      <div class="flex flex-wrap items-center gap-2 text-sm">
        <StatusPill domain="plan" value={plan.status} />
        {#if plan.signal_kind_texts.length}<span class="text-xs text-muted-foreground">信号：{plan.signal_kind_texts.join('、')}</span>{/if}
      </div>
      <dl class="grid grid-cols-[5.5rem_1fr] gap-x-2 gap-y-0.5 text-sm">
        <dt class="text-muted-foreground">入场区间</dt>{' '}
        <dd class="tabular-nums">{moneyText(plan.levels.entry_low)}–{moneyText(plan.levels.entry_high)}</dd>
        <dt class="text-muted-foreground">止损</dt>{' '}
        <dd class="tabular-nums">{moneyText(plan.levels.stop)}</dd>
        <dt class="text-muted-foreground">目标位</dt>
        <dd><PlanTargets levels={plan.levels} sources={plan.target_sources} stage={plan.stage} /></dd>
        <dt class="text-muted-foreground">股数</dt>
        <dd>{#if plan.shares}{plan.shares} 股{:else}没算{/if}</dd>
        {#if plan.valid_until}<dt class="text-muted-foreground">有效至</dt><dd>{plan.valid_until}</dd>{/if}
      </dl>
      {#if plan.short}<p class="text-sm text-warn">钱不够，差 {moneyText(plan.short_amount)}</p>{/if}
      {#each planNotes(plan) as note, index (index)}<p class="text-xs text-muted-foreground">{note}</p>{/each}
      <div><a class="text-sm underline" href={`#plans/${plan.plan_id}`}>打开计划</a></div>
    {:else if hasBuySignal}
      <p class="text-sm text-muted-foreground">今天有买入信号，还没有计划：要等二次确认，价位与股数由系统按规则算。</p>
    {:else}
      <p class="text-sm text-muted-foreground">今天没有买入信号，不出计划。</p>
    {/if}
  </PageCard>

  <PageCard title="背景" tag="不触发买卖">
    <dl class="grid grid-cols-[5.5rem_1fr] gap-x-2 gap-y-1 text-sm">
      <dt class="text-muted-foreground">估值</dt>
      <dd>
        {#if bg.pe.status === 'ok'}
          PE {bg.pe.pe}{#if bg.pe.position !== null}，处在自己近一年区间（{bg.pe.low}–{bg.pe.high}）的 {wholePct(bg.pe.position)} 位置{/if}
        {:else if bg.pe.status === 'loss'}
          亏损，无 PE
        {:else}
          无数据
        {/if}
      </dd>
      <dt class="text-muted-foreground">财报</dt>
      <dd class="grid gap-0.5">
        <span>
          {#if bg.earnings.next_date}下次财报 {bg.earnings.next_date}{#if bg.earnings.sessions_to !== null}{bg.earnings.sessions_to === 0 ? '（今天）' : `（${bg.earnings.sessions_to} 个交易日后）`}{/if}{:else}没有已知的财报日{/if}
        </span>
        {#each bg.earnings.growth.slice(0, 1) as row, index (index)}
          <span>{row.period} 营收同比 {pctText(row.revenue_yoy, true)}，利润同比 {pctText(row.net_income_yoy, true)}</span>
        {/each}
        {#if bg.earnings.last_gap}
          <span>上次财报（{bg.earnings.last_gap.date}）后跳空{bg.earnings.last_gap.direction === 'up' ? '上涨' : '下跌'} {pctText(bg.earnings.last_gap.pct)}</span>
        {/if}
      </dd>
      <dt class="text-muted-foreground">行业</dt>
      <dd>
        {#if bg.industry.group}
          {bg.industry.group}（{TIER_TEXT[bg.industry.tier] ?? bg.industry.tier}）：相对大盘，近 20 日 {pctText(bg.industry.rs20, true)}，近 60 日 {pctText(bg.industry.rs60, true)}
        {:else}
          没有行业数据
        {/if}
      </dd>
    </dl>
  </PageCard>

  <PageCard title="这只股票的历史信号" tag={past?.run ? `回测截至 ${past.run.through}` : undefined}>
    {#if past?.run?.stale}<p class="text-xs text-warn">回测已超过 90 天，建议重跑</p>{/if}
    <DataBlock state={history.state === 'ready' && past && past.status !== 'ok' ? 'empty' : history.state} message={history.error || past?.note || '没有回测记录'} onRetry={() => void history.load()} skeleton="row">
      {#if past && past.status === 'ok'}
        {#if past.total === 0}
          <p class="text-sm text-muted-foreground">回测区间里这只股票没有出现过买入信号</p>
        {:else}
          <Table.Root aria-label="历史信号">
            <Table.Header>
              <Table.Row>
                <Table.Head>信号日</Table.Head>
                <Table.Head>类型</Table.Head>
                <Table.Head>结果</Table.Head>
                <Table.Head class="text-right">R</Table.Head>
                <Table.Head class="text-right">持有天数</Table.Head>
              </Table.Row>
            </Table.Header>
            <Table.Body>
              {#each pastRows as row, index (index)}
                <Table.Row>
                  <Table.Cell class="whitespace-nowrap tabular-nums">{row.session}</Table.Cell>
                  <Table.Cell>{row.kinds_text.join('、')}</Table.Cell>
                  <Table.Cell>{row.status_text}{#if row.exit_reason_text}（{row.exit_reason_text}）{/if}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{plain(row.r_net)}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{plain(row.sessions_held)}</Table.Cell>
                </Table.Row>
              {/each}
            </Table.Body>
          </Table.Root>
          <p class="text-xs text-muted-foreground">共 {past.total} 次{#if past.total > pastRows.length}，上面是最近 {pastRows.length} 次{/if}{#if past.run}{' · '}回测截至 {past.run.through}{/if}</p>
        {/if}
      {/if}
    </DataBlock>
  </PageCard>

  <PageCard title="该信号的计分">
    {#if detail.stats.length}
      <SignalStats kinds={detail.stats} />
    {:else}
      <p class="text-sm text-muted-foreground">今天没有信号，没有计分可看。</p>
    {/if}
  </PageCard>
</div>
