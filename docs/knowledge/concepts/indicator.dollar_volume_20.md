---
id: indicator.dollar_volume_20
title: 20 日平均成交额
group: indicator
version: 1
applies_to: [indicator-1]
summary: "最近 20 日 收盘价 × 成交量 的平均值，单位美元。v3.5 起没有每日筛选，它只作为登记的指标保留。"
related: [indicator.screen_rs]
sources: [investment_assistant/derivation/indicators/screen_metrics.py, investment_assistant/derivation/indicators/registry.py]
---

## 是什么

成交额是一天里成交的钱数，比成交量更能说明一只股票是不是「好进好出」。它原来是每日筛选的流动性门槛；v3.5 起筛选已换成[关注名单](plan.watchlist.md)，这个指标只留在指标登记表里。

## 怎么算 / 从哪来

- 20 日平均成交额 = 最近 20 根日线各自的（收盘价 × 成交量）之和 ÷ 20，价格用拆股调整的收盘价，单位美元。

## 在系统里哪里看到

- 只在指标登记表里（见[指标登记](indicator.registry.md)）。

## 注意

- 它只衡量过去 20 天的活跃度，不保证你下单时的成交质量。
