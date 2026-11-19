---
id: rule.earnings_gap_down
title: 财报跳空向下
group: rule
version: 1
applies_to: [rules-1]
summary: "旧规则 v1 的卖出信号（v3.5 起不再运行）：8-K Item 2.02 财报发布后的第一个交易日，开盘较前收盘跳空 ≤ −3%，且收盘不高于开盘。"
related: [rule.earnings_gap_up, indicator.gap, plan.signals]
sources: [investment_assistant/analysis/rules.py, docs/archive/v2/features/daily-plan.md]
---

## 是什么

财报不及预期时，股价常在次日低开，并且当天没有收回来。这条旧规则把这样的股票标成**卖出**信号。v3.5 起每日流程不再运行这条规则；现在的买入与持仓信号见[五个信号](plan.signals.md)。它与[财报跳空向上](rule.earnings_gap_up.md)是同一个事件、方向相反。

## 怎么算 / 从哪来

- 事件与时点判断同[财报跳空向上](rule.earnings_gap_up.md)：8-K Item 2.02，按 SEC 受理时间换算，盘中发布不触发。
- 条件：该日开盘较前一日收盘的跳空 `gap` ≤ −3%（见[跳空幅度](indicator.gap.md)），且当日收盘 ≤ 开盘。
- 规则触发时冻结 `open`、`close`、`prev_close`、`gap`。

## 在系统里哪里看到

- v3.5 之前出现在「今日」决策单元的「触发依据」里；v3.5 起页面与简报不再显示。

## 注意

- 当时没有持仓的卖出信号标记「回避」；同日同时有买入信号则标「冲突」，见冲突与回避。
- 受理时间缺失时只记 `earnings_time_unknown`，不猜；价格前置条件同其它规则。
- 规则**未经验证**（Phase 0 Gate HOLD）。
