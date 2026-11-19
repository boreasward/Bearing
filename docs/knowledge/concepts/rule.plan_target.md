---
id: rule.plan_target
title: 计划目标
group: rule
version: 1
applies_to: [rules-1]
summary: "卖出指令，仅限有计划的持仓：最高价触及目标位，按分批出场卖出三分之一（第三目标位不卖）。"
related: [plan.targets, rule.plan_stop, rule.position_drawdown]
sources: [investment_assistant/analysis/rules.py, docs/archive/v2/features/daily-plan.md]
---

## 是什么

计划里的目标位到了，按计划落袋一部分：持仓第一次碰到第一、第二目标位的那天各产生**卖出三分之一**的指令，同时抬高剩余部分的止损；第三目标位不卖，止损改为跟着波段低点走。

## 怎么算 / 从哪来

- 只对**有计划的持仓**生效，计划的选取同[计划止损](rule.plan_stop.md)。
- 条件：当天最高价 ≥ 下一个还没到过的[目标位](plan.targets.md)（买入当天不认目标位）。
- 每个目标位只触发一次；股数的算法（三分之一、向下取整、不够分时的规则）见[三个目标位与分批出场](plan.targets.md)。

## 在系统里哪里看到

- 「今日」有计划的持仓所在的决策单元；推导视图的触发段。「目标一此前未触及」这一条依赖计划状态，页面如实标「未冻结，无法复核」。

## 注意

- 同一天既触及目标位又触及止损时，只按止损处理；同一天跨过两个目标位，卖出合并成一条指令。
- 实际卖多少、什么价卖由你决定并录入成交，记录的卖出会冲抵指令；规则**未经验证**。
