# 「带进对话」「就这个继续问」页面对照（AC-14、AC-15）

对照方式：读 `web/src` 里全部 `bringToChat` / `onBring` 调用点，逐个对到 React 版；带入对象由组件测试断言。没有做浏览器截图对照。

行为相同点：把对象追加到下一句提问前面、跳到对话页、光标进输入框。

| 页面 | `web/` 位置 | 带入对象 | React 位置 | 结果 |
| --- | --- | --- | --- | --- |
| 今日 | `home/TodayActions.svelte` 每条操作 | 计划（股票 + 编号） | `features/today/TodayActions.tsx` | 本期补齐，一致 |
| 账户 | `views/cards/AccountPositions.svelte` 持仓行 | 股票 | `features/account/AccountPage.tsx`（经 `AccountPositions`） | 本期补齐，一致 |
| 账户 | `views/AccountView.svelte` 成交流水行 | 有计划编号时为计划，否则股票 | `features/account/AccountPage.tsx` | 本期补齐，一致 |
| 计划 | `home/PlanCard.svelte` 卡脚（各状态） | 计划 | `features/plans/PlanCard.tsx` | 本期补齐，一致 |
| 复盘 | `home/RetrospectPanel.svelte` 执行复盘每行 | 计划 | `features/retrospect/RetrospectPage.tsx` | 本期补齐，一致 |
| 关注 | `home/CheckupCard.svelte` 体检卡头 | 股票 | `features/watch/CheckupCard.tsx` | 本期补齐，一致 |
| 行情 | `views/cards/MarketCard.svelte`「关注的标的」行 | 有计划时为计划，否则股票 | `features/market/MarketCard.tsx`（`full`） | 本期补齐，一致 |
| 今日 | `views/cards/MarketCard.svelte` 简版行情卡 | —（旧页面没有按钮） | `MarketCard`（`brief`） | 两边都没有 |
| 看板侧栏 | `drawer/DashboardPane.svelte` 三处 | 计划或股票 | `shell/DashboardPane.tsx` | 第 4 期已有 |
| 行情侧栏 | `MarketCard` ETF 代码旁、关注行 | 股票；计划或股票 | `shell/MarketPane.tsx` | 第 4 期已有 |
| 对话结果卡 | `views/cards/CardFrame.svelte`「就这个继续问」 | 结果里的股票或计划 | `features/chat/CallFrame.tsx` | 第 4 期已有 |
| 对话结果卡 | `views/cards/PlanSnapshotCard.svelte` 多计划列表每行 | 计划 | `features/chat/ResultCards.tsx` | 第 4 期已有 |
| 对话结果卡 | 账户卡持仓行 | 股票 | `features/chat/ResultCards.tsx` | 第 4 期已有 |

测试：`frontend/src/features/bring.test.tsx`（各页面位置与带入对象）、`frontend/src/App.test.tsx`（从页面带入后跳到对话并聚焦）。设计守护测试 `design-guards.test.ts` 通过。
