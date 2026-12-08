# 去重记录（AC-1、AC-2、AC-3）

## 执行侧对照表（T2：`internal/domain/backtest/execport` → 归属包）

| `execport` 符号 | 归属包符号 | 备注 |
| --- | --- | --- |
| `Split`、`FactorAfter`、`PriceAsOf`、`BarsAsOf` | `basis.Split`、`basis.FactorAfter`、`basis.PriceAsOf`、`basis.BarsAsOf` | 归属包的日线是浮点；`research/facts/ledger.go` 的 `barsAsOf` 只做类型转换 |
| `Trade`、`Build`、`ClosedLot`、`Lot`、`Position`、`Book`、`PositionError` | `account.Trade`、`account.Build`、`account.Closed` 等 | 归属包的成交 id 是字符串，同一时刻按 id 文字排序，两边规则相同 |
| `CashFlow`、`PositionRow`、`Ledger`、`BuildLedger` | `account.CashFlow`、`account.LedgerPosition`、`account.LedgerView`、`account.Ledger` | |
| `EquityRecord`、`SizingSnapshot`、`Snapshot`、`Reconciliation`、`Reconcile` | `account.Equity`、`account.SizingSnapshot`、`account.Sizing`、`account.Reconciliation`、`account.Reconcile` | |
| `Cent`、`Levels`、`RuleLevels`、`Validity`、`Earnings`、`EarningsFlags`、`SizingParams`、`SizeInput`、`Sizing`、`Size`、`ValidSessions` | `basis.Cent`、`plan.*` 同名 | 归属包的 `Size` 把参数平铺在 `SizeInput` 上 |
| `Plan`、`Event`、`PendingCheck`、`Base`、`HoldingInput`、`Holding`、`HoldingCheck`、`Action`、`NextAction`、`SplitAdjust`、`HeldSessions` | `plan.*` 同名（`Base` 拆成 `BaseQuantity` + `BaseUnknown`，`PendingCheck` 返回 `plan.Hit`） | |
| `Level`、`TrancheShares`、`SignalPlan`、`SignalLevels`、`Adopted`、`AdoptedTargets` | `targets.Level`、`targets.TrancheShares`、`targets.Signal`、`targets.SignalLevels`、`targets.Adopted`、`targets.AdoptedTargets` | |
| `SimPlan`、`Reading`、`Context`、`SimInput`、`Sell`、`Simulation`、`Hypothetical` | `retrospect.Plan`、`retrospect.Context`、`retrospect.ContextFunc`、`retrospect.Options`、`retrospect.Sell`、`retrospect.Simulation`、`retrospect.Hypothetical` | |

### 方法

删除 `execport` 之前跑了一次临时差分测试（不提交）：随机生成 20 万组输入，同时喂给两份实现的逐日持仓检查、两种目标位、持仓账本，比较结果与事件文字，**没有差异**。归属包本身由 Python 导出的金样验证；回测与事实任务改完后，`contracts/golden/backtest`、`contracts/scenarios/` 的测试全部通过。

### 两份行为不一致处与取舍

| 函数 | 输入 | `execport` | 归属包（改之前） | Python | 取舍 |
| --- | --- | --- | --- | --- | --- |
| 待入场计划复查 `pending_check` | 收盘是库里的浮点 `31.2`，止损 `31.20` | 跌破（按浮点精确比较） | 不跌破（按十进制比较） | 跌破（float 与 Decimal 精确比较） | 归属包加 `plan.Bar.FloatClose`，设了就精确比较；`plan.TestPendingCheckComparesTheStoredFloatExactly` 固定 |
| 下一步操作 `next_action` | `sell_instruction = target` 而 `sell_quantity` 为空 | 落到后面的止损单规则 | 给「下次开盘卖出 None 股」 | 同归属包 | 用归属包。库约束下这个组合不出现 |
| 拆股调整 `split_adjust` 的返回类型 | 任意 | `map[string]any`，原样十进制 | `map[string]basis.Dec` | 股数改前是 int，其余 Decimal（写库时归一） | 归属包不变，`research/facts/ledger.go` 的 `splitValues` 按 Python 的类型还原后再写事件 |
| 逐日持仓事件里的价格 | 抬止损事件 | 原样十进制（写库时归一） | `basis.Dec`（保留小数位） | Decimal（写库时归一） | 调用方用 `plainValues` 转回十进制 |
| 股数为 0 的买入 | `quantity = 0` | 进程 panic | 返回 `PositionError` | 抛异常 | 用归属包。库约束下不出现 |
