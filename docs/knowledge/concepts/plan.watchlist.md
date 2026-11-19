---
id: plan.watchlist
title: 关注名单
group: plan
version: 1
applies_to: [plan-1]
summary: "最多 30 只，每只记代码、行业、在供应链上的位置和关注理由；系统每天为名单与持仓各做一次体检，只有名单里（或你点名）的股票才会出买入计划。"
related: [plan.signals, plan.targets, plan.status]
sources: [investment_assistant/toolsurface/watchlist.py, investment_assistant/facts/watchlist.py, investment_assistant/facts/checkups.py, investment_assistant/db.py]
---

## 是什么

关注名单是你自己盯的股票，系统不再替你筛选。每只记：代码、行业（自由文字，如「半导体设备」）、在供应链上的位置（一句话）、关注理由。名单上限 30 只，满了 `watchlist_add` 会拒绝并说明。

## 怎么算 / 从哪来

- **加入方式**：你在对话里说一个行业，agent 列出候选，说明各自在链条上的位置和理由，**候选来自模型自己的知识，可能过时**，对话里必须这样说明；对你感兴趣的，先 `ensure_data` 补齐数据，再用 `get_checkup` 看体检；你确认之后才用 `watchlist_add` 写入。你也可以直接点名加入、移出。
- **移出**：有待入场计划的股票，计划一并作废（事件理由「移出关注名单」）；有持仓的不许移出。
- 每天的体检覆盖名单里的每只股票和每只持仓；纳指 100 的日线仍在采集，只用于市场温度与行业强弱。
- 名单页排序：有买入信号或卖出指令的在前，持仓其次，其余按离最近关键价位的距离由近到远。

## 在系统里哪里看到

- 页面「关注」页：左边名单一览，点开是单只股票的体检（结论与理由、关键价位、买入计划、背景、该信号的计分）。
- 对话里 `get_watchlist`、`get_checkup`；写入用 `watchlist_add`、`watchlist_remove`（先复述，确认后才写）。

## 注意

- 名单之外的股票也可以在对话里点名做体检，不写库；对话里的买入计划同样要求当天有买入信号。
- 行业与链条位置是你和 agent 一起写下的说明，不参与任何信号计算。
