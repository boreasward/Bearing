---
id: plan.stop
title: 止损
group: plan
version: 2
applies_to: [plan-1]
summary: "来自买入信号的止损（信号低点下方留 0.25 ATR 的缓冲，离入场下沿至少 0.5 ATR）；之后只上不下，到目标位时分阶段抬高；任一交易日最低价触及即按止损处理。"
related: [indicator.atr14, plan.ref_price, plan.targets, plan.signals, rule.plan_stop]
sources: [investment_assistant/execution/targets.py, investment_assistant/execution/plan_line.py, docs/archive/v2/features/daily-plan.md]
---

## 是什么

止损是你为这笔交易事先认定「判断错了」的价位：触及就认赔离场，把单笔亏损控制在可接受的范围内。它同时是整份计划风险的度量，仓位和 R 都以它为准。

## 怎么算 / 从哪来

- 买入计划的止损取自触发它的[买入信号](plan.signals.md)；离入场区间下沿不足 0.5 ATR 时放宽到 0.5 ATR；离信号日收盘超过 3 ATR 时照常出计划，提示「止损较远，股数少」。
- 每股风险 = 信号日收盘 − 止损；[建议仓位](plan.sizing.md)按它反推股数，[目标位](plan.targets.md)的倍数也从它量起。
- 补录的持仓（没有计划的买入）：止损取最新收盘下方 2 ATR，你可以在对话里上调。
- **只上不下**：到第一、第二、第三目标位时系统按[分批出场](plan.targets.md)抬高止损，第三目标位之后跟着新确认的波段低点走；你在对话里调高止损要求新止损高于当前止损且低于最新收盘，调低被拒。
- 触及判定：持仓后的任一交易日，**最低价 ≤ 当天生效的止损**即触及，剩余全部按止损出局；当天抬高的止损从下一个交易日起生效；买入当天止损只看收盘价。

## 在系统里哪里看到

- 计划卡片的止损与「止损单需上调」提示；简报的持仓体检；对话里 `get_positions` 的 `stop`。

## 注意

- 止损是一个价位，不是保证：隔夜跳空、停牌时成交价可能远差于止损。
- 拆股后，计划的价位按拆股比例换算后再与行情比较。
- 规则**未经验证**。
