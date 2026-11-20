<script lang="ts">
  import * as Table from '$lib/ui/table/index'
  import PageHeader from '$lib/ui/domain/PageHeader.svelte'
  import TonePill from '$lib/ui/domain/TonePill.svelte'
  import { createResource } from '$lib/stores/resource.svelte'
  import { fmtBeijing } from '$lib/format'
  import { DASH, edgeText, plain, ratioPct } from '$lib/home/backtest-text'
  import type { BacktestLive, BacktestPage, BacktestStats } from '$lib/home/types'
  import PageCard from './PageCard.svelte'
  import ResourceBlock from './ResourceBlock.svelte'

  // 回测页（v3.6 spec §5.8）：运行信息、三句固定说明，然后是按信号类型的总表（对照与实盘计分并排）、
  // 信号类型 × 市场环境、信号类型 × 行业、按年份。每张表都写明分组层级与回测截止日，数字旁是已结束的笔数，
  // 三张分组表还给涉及几只股票、跨几个月（信号扎堆时次数不等于独立样本）；
  // 样本不足的格子只写「样本不足」，不给胜率或平均 R。实盘那几列同理：某一期已计分的次数不够实盘自己的
  // 样本规则就写「样本不足」，够了才给平均数，旁边是已计分的次数。status 不是 ok 时整页只有 note 和运行信息。
  const page = createResource<BacktestPage>('/api/backtest')
  const data = $derived(page.data)
  const run = $derived(data?.run ?? null)
  const through = $derived(run?.through ?? '')
  const ready = $derived(data?.status === 'ok')
  const KIND_TEXT: Record<string, string> = { pullback_end: '回调结束', range_breakout: '整理突破', oversold_base: '超跌企稳' }
  const kindText = (kind: string) => data?.by_kind.find(row => row.kind === kind)?.kind_text ?? KIND_TEXT[kind] ?? kind
  // 总表里回测统计列的个数（含股票数、月份数与 5 / 10 / 20 日涨跌）：样本不足时一个单元格占满
  const STAT_COLUMNS = 12
  const RETURN_DAYS = ['5', '10', '20']
  // 超跌企稳的数字都偏乐观（成分股只取今天的）：凡是它的行都带这个标记
  const optimistic = (kind: string) => kind === 'oversold_base'
  // 滑点是比例字符串（"0.0005"），写成每边的百分数（0.05%）
  const slipText = (value: unknown) => {
    const n = Number(value)
    return value === null || value === undefined || value === '' || !Number.isFinite(n) ? DASH : `${Number((n * 100).toFixed(3))}%`
  }
  // 实盘某一期：够样本才给平均数（并写已计分的次数），否则「样本不足」；够了但没算出来写 —
  const liveCell = (live: BacktestLive, day: string) =>
    live.sufficient?.[day] ? `${ratioPct(live.ret?.[day])}（${live.n?.[day] ?? 0} 次）` : null
  // 运行报告里值得说的几类股票：空的不写
  const problems = $derived.by(() => {
    const groups: [string, string[] | undefined][] = [
      ['取不到数据', run?.failed],
      ['重放出错', run?.errors],
      ['纳指 100 里没有日线', run?.market_missing],
      ['日线不是最新', run?.behind],
    ]
    return groups.filter((group): group is [string, string[]] => (group[1]?.length ?? 0) > 0)
  })
  const paramLines = $derived.by(() => {
    const params = (run?.params ?? {}) as Record<string, unknown>
    const known = (key: string) => params[key] !== undefined && params[key] !== null
    return [
      known('slippage') ? `滑点（每边）${slipText(params.slippage)}` : null,
      known('hold_cap') ? `持有上限（交易日）${params.hold_cap}` : null,
      known('valid_sessions') ? `有效期（交易日）${params.valid_sessions}` : null,
      known('control_stop_atr') ? `对照止损（ATR）${params.control_stop_atr}` : null,
    ].filter((line): line is string => line !== null)
  })
</script>

{#snippet statCells(stats: BacktestStats)}
  <Table.Cell class="text-right tabular-nums">{stats.signals}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{stats.filled}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{stats.tickers}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{stats.months}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{ratioPct(stats.fill_rate)}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{ratioPct(stats.win_rate)}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{plain(stats.avg_r)}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{plain(stats.payoff)}</Table.Cell>
  <Table.Cell class="text-right tabular-nums">{plain(stats.hold_median)}</Table.Cell>
  {#each RETURN_DAYS as day (day)}<Table.Cell class="text-right tabular-nums">{ratioPct(stats.ret?.[day])}</Table.Cell>{/each}
{/snippet}

{#snippet statHead()}
  <Table.Head class="text-right">出现</Table.Head>
  <Table.Head class="text-right">已结束</Table.Head>
  <Table.Head class="text-right">股票数</Table.Head>
  <Table.Head class="text-right">月份数</Table.Head>
  <Table.Head class="text-right">成交率</Table.Head>
  <Table.Head class="text-right">胜率</Table.Head>
  <Table.Head class="text-right">平均 R</Table.Head>
  <Table.Head class="text-right">盈亏比</Table.Head>
  <Table.Head class="text-right">持有中位（天）</Table.Head>
  {#each RETURN_DAYS as day (day)}<Table.Head class="text-right">回测 {day} 日涨跌</Table.Head>{/each}
{/snippet}

{#snippet insufficient(span: number)}
  <Table.Cell colspan={span} class="text-muted-foreground">样本不足</Table.Cell>
{/snippet}

<div class="grid gap-4 p-4">
  <PageHeader level={1} title="回测" />
  <ResourceBlock resource={page} emptyMessage="还没有回测结果">
    {#if data}
      {#if run}
        <PageCard title="运行信息">
          <p class="text-sm">回测截至 {run.through} · 起算 {run.start}</p>
          {#if run.stale}<p class="text-sm text-warn">回测已超过 90 天，建议重跑</p>{/if}
          <ul class="grid gap-0.5 text-sm text-muted-foreground">
            <li>股票池 {run.pool_size} 只（成分股截至 {run.pool_as_of}）</li>
            {#each problems as [label, tickers] (label)}<li>{label} {tickers.length} 只：{tickers.join('、')}</li>{/each}
            <li>信号 {run.counts.signals} 次 · 对照 {run.counts.controls} 次 · 未结束 {run.counts.unfinished} 笔</li>
            {#if paramLines.length}<li>参数与成本假设：{paramLines.join(' · ')}</li>{/if}
            <li>完成于 {fmtBeijing(run.finished_at)}</li>
          </ul>
          {#if data.notes.length}
            <ul class="grid gap-0.5 text-sm" aria-label="固定说明">
              {#each data.notes as note (note)}<li>{note}</li>{/each}
            </ul>
          {/if}
        </PageCard>
      {/if}
      {#if !ready}
        <p class="text-sm text-muted-foreground">{data.note ?? '还没有回测结果'}</p>
      {:else}
        <PageCard title="按信号类型" tag={`分组层级：信号类型，不分市场环境与行业 · 回测截至 ${through}`}>
          <Table.Root aria-label="按信号类型">
            <Table.Header>
              <Table.Row>
                <Table.Head>信号类型</Table.Head>
                {@render statHead()}
                <Table.Head class="text-right">实盘出现</Table.Head>
                {#each RETURN_DAYS as day (day)}<Table.Head class="text-right">实盘 {day} 日涨跌</Table.Head>{/each}
                <Table.Head>对照层级</Table.Head>
                <Table.Head class="text-right">对照已结束</Table.Head>
                <Table.Head class="text-right">对照平均 R</Table.Head>
                <Table.Head>相对对照</Table.Head>
              </Table.Row>
            </Table.Header>
            <Table.Body>
              {#each data.by_kind as row (row.kind)}
                <Table.Row>
                  <Table.Cell class="whitespace-nowrap">
                    {row.kind_text}{#if row.optimistic}{' '}<TonePill tone="warn" text="偏乐观" />{/if}
                  </Table.Cell>
                  {#if row.stats}{@render statCells(row.stats)}{:else}{@render insufficient(STAT_COLUMNS)}{/if}
                  <Table.Cell class="text-right tabular-nums">{row.live.count}</Table.Cell>
                  {#each RETURN_DAYS as day (day)}
                    {@const cell = liveCell(row.live, day)}
                    {#if cell}<Table.Cell class="text-right tabular-nums">{cell}</Table.Cell>{:else}<Table.Cell class="text-right text-muted-foreground">样本不足</Table.Cell>{/if}
                  {/each}
                  <Table.Cell class="whitespace-nowrap text-xs">{row.control?.level_text ?? DASH}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{row.control ? row.control.filled : DASH}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{plain(row.control?.avg_r)}</Table.Cell>
                  <Table.Cell class="whitespace-nowrap text-xs">{edgeText('', row.control?.edge_r, ' R', value => Number(value).toFixed(2)) ?? DASH}</Table.Cell>
                </Table.Row>
              {/each}
            </Table.Body>
          </Table.Root>
        </PageCard>

        <PageCard title="信号类型 × 市场环境" tag={`分组层级：信号类型 × 市场环境，不分行业 · 回测截至 ${through}`}>
          <Table.Root aria-label="信号类型 × 市场环境">
            <Table.Header>
              <Table.Row><Table.Head>分组</Table.Head>{@render statHead()}</Table.Row>
            </Table.Header>
            <Table.Body>
              {#each data.by_kind_regime as row (`${row.kind}|${row.regime}`)}
                <Table.Row>
                  <Table.Cell class="whitespace-nowrap">{row.level_text}{#if optimistic(row.kind)}{' '}<TonePill tone="warn" text="偏乐观" />{/if}</Table.Cell>
                  {#if row.stats}{@render statCells(row.stats)}{:else}{@render insufficient(STAT_COLUMNS)}{/if}
                </Table.Row>
              {/each}
            </Table.Body>
          </Table.Root>
        </PageCard>

        <PageCard title="信号类型 × 行业" tag={`分组层级：信号类型 × 行业，不分市场环境 · 回测截至 ${through}`}>
          <Table.Root aria-label="信号类型 × 行业">
            <Table.Header>
              <Table.Row><Table.Head>分组</Table.Head>{@render statHead()}</Table.Row>
            </Table.Header>
            <Table.Body>
              {#each data.by_kind_industry as row (`${row.kind}|${row.industry}`)}
                <Table.Row>
                  <Table.Cell class="whitespace-nowrap">{row.level_text}{#if optimistic(row.kind)}{' '}<TonePill tone="warn" text="偏乐观" />{/if}</Table.Cell>
                  {#if row.stats}{@render statCells(row.stats)}{:else}{@render insufficient(STAT_COLUMNS)}{/if}
                </Table.Row>
              {/each}
            </Table.Body>
          </Table.Root>
        </PageCard>

        <PageCard title="按年份" tag={`分组层级：信号类型 × 年份，不分市场环境与行业 · 回测截至 ${through}`}>
          <Table.Root aria-label="按年份">
            <Table.Header>
              <Table.Row>
                <Table.Head>年份</Table.Head>
                <Table.Head>信号类型</Table.Head>
                <Table.Head class="text-right">出现</Table.Head>
                <Table.Head class="text-right">已结束</Table.Head>
                <Table.Head class="text-right">平均 R</Table.Head>
              </Table.Row>
            </Table.Header>
            <Table.Body>
              {#each data.by_year as row (`${row.year}|${row.kind}`)}
                <Table.Row>
                  <Table.Cell class="tabular-nums">{row.year}</Table.Cell>
                  <Table.Cell>{kindText(row.kind)}{#if optimistic(row.kind)}{' '}<TonePill tone="warn" text="偏乐观" />{/if}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{row.signals}</Table.Cell>
                  <Table.Cell class="text-right tabular-nums">{row.filled}</Table.Cell>
                  {#if row.avg_r === null}
                    <Table.Cell class="text-right text-muted-foreground">样本不足</Table.Cell>
                  {:else}
                    <Table.Cell class="text-right tabular-nums">{row.avg_r}</Table.Cell>
                  {/if}
                </Table.Row>
              {/each}
            </Table.Body>
          </Table.Root>
        </PageCard>
      {/if}
    {/if}
  </ResourceBlock>
</div>
