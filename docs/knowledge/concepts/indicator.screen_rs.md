---
id: indicator.screen_rs
title: 筛选相对强弱
group: indicator
version: 1
applies_to: [indicator-1]
summary: "RS = ½(r20 − r20(QQQ)) + ½(r60 − r60(QQQ))；基准是 QQQ。v3.5 起没有每日筛选，它只作为登记的指标保留，不参与任何排序或信号。"
related: [indicator.relative_strength, indicator.dollar_volume_20]
sources: [investment_assistant/derivation/indicators/screen_metrics.py, investment_assistant/derivation/indicators/registry.py]
---

## 是什么

最近 20 日和 60 日各比 QQQ 强多少的平均。它原来给每日筛选的候选排序；v3.5 把筛选换成了[关注名单](plan.watchlist.md)，这个指标留在指标登记表里，没有任何结论依赖它。

## 怎么算 / 从哪来

- r20 = 全复权收盘价的 20 日收益，r60 同理；对基准 QQQ 也算一遍。
- RS = ½ × (r20 − r20(QQQ)) + ½ × (r60 − r60(QQQ))。20 日和 60 日权重各一半。

## 在系统里哪里看到

- 只在指标登记表里（见[指标登记](indicator.registry.md)）；页面和 agent 的工具里没有它。

## 注意

- 基准是 QQQ，不是[相对 SPY 强弱](indicator.relative_strength.md)里用的 SPY；两个数不能互相比较。
- 它只是价格表现的比较，不代表后市表现。
