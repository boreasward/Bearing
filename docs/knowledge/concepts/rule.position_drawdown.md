---
id: rule.position_drawdown
title: 持仓回撤
group: rule
version: 1
applies_to: [rules-1]
summary: "旧规则 v1 的卖出信号（v3.5 起不再运行），仅限没有计划的持仓：收盘较成本跌 ≥ 8%，或较持仓以来最高收盘回撤 ≥ 12%。"
related: [rule.plan_stop, plan.stop, plan.signals]
sources: [investment_assistant/analysis/rules.py, docs/archive/v2/features/daily-plan.md]
---

## 是什么

对于没有事先定好止损的持仓，这条规则提供一道兜底：亏得太多或从高点回吐太多，就提醒你卖出。动作是**卖出**。v3.5 起每日流程不再运行这条规则；现在的买入与持仓信号见[五个信号](plan.signals.md)。没有计划的持仓现在由补录时自动定的止损与三个目标位管，见[计划止损](rule.plan_stop.md)。

## 怎么算 / 从哪来

- 只对**没有计划的持仓**生效：持仓的当前未平仓批次里，没有哪一笔买入的决定关联了计划。有计划的持仓改用[计划止损](rule.plan_stop.md)和[计划目标](rule.plan_target.md)。
- 满足任一条即触发（价格为拆股调整的收盘价）：
  - 收盘较持仓平均成本下跌 ≥ 8%（`cost_stop` = 0.08）；
  - 收盘较**开仓以来最高收盘**回撤 ≥ 12%（`trailing_stop` = 0.12）。
- 规则触发时冻结 `close`、`avg_cost`、`high_since_opened`、`from_cost`、`from_high` 和命中了哪一条（`triggered`）。

## 在系统里哪里看到

- v3.5 之前出现在「今日」持仓对应的决策单元里；v3.5 起不再显示。

## 注意

- 持仓成本与开仓日来自你录入的成交，见持仓与成交；成交录错会让它判断错。
- 阈值固定、没有调参；规则**未经验证**（Phase 0 Gate HOLD）。
