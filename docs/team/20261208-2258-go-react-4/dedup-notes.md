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

## 分析侧（T3）

| 原副本 | 归属 | 备注 |
| --- | --- | --- |
| `domain/plan/calendar.go` | `domain/calendar`（新增导出 `IsHoliday`） | 日历金样测试一起搬到 `domain/calendar` |
| `portfolio/analysis/{signals,swings,atr,levels}.go` | `signals.On`、`signals.Default().With`、`swings.LowSince`、`indicators.ATR14`、`checkup.KeyLevels`、`checkup.LevelText`、`checkup.SignalReason` | 两份 Python 对照数据搬到 `domain/checkup/testdata/` |
| `portfolio/service/plancard.go`、`domain/retrospect` 的信号中文名 | `signals.Text`、`signals.NameOf`、`signals.Kinds` | |
| `research/view/texts.go`、`backtest_stats.go`、`facts/reference.go` 的历史参照 | `backtest.Pick`、`research/reference`（页面、简报、工具共用）、`regime.Text` | 页面和事实任务各写过一份「历史参照」，合成 `research/reference` |
| `research/view.SignalStats` 自带的 SQL | `research/repository.SignalStats` | 同一服务里的两份查询 |
| `domain/indicators` 的十进制加减乘除与文本 | `domain/basis` | `indicators` 保留原有函数名，只做转发；`basis` 补上了短数的快速路径 |
| `domain/pyjson` 的时间格式化 | `basis.Isoformat` | |

读助手配置：`portfolio/service/env.go`、`research/view/session.go` 在合并分支时已经只经 `config.LoadAssistant`，没有另读文件的代码；本次只把重复的默认路径常量合成一个。

### 方法

删除之前各跑一次临时差分测试（不提交）：`portfolio/analysis` 与归属函数在 600 条随机日线上（578 次命中趋势破坏）**没有差异**；两套十进制函数与两份时间格式化各 10 万组随机输入**没有差异**。归属包由 Python 金样验证。

### 两份行为不一致处与取舍

| 函数 | 输入 | 副本（改之前） | 归属包（改之前） | Python | 取舍 |
| --- | --- | --- | --- | --- | --- |
| 信号参数覆盖 | `v3.signals` 里有不存在的键 | `portfolio/analysis` 忽略；页面的回测参数比较当作「参数已变」 | 返回错误 | `dataclasses.replace` 抛 `TypeError` | 用归属包：报错 |
| 信号参数覆盖 | 整数参数给负数 | `portfolio/analysis` 英文报错 | 接受 | 接受（`SignalParams` 不校验整数范围） | 用归属包 |
| 回测历史参照的对照组 | 单元格或对照组的 `avg_r` 缺失 | 页面给 `null` | `backtest.Pick` panic | 取不到就是 `None` | `backtest.Control` 的 `AvgR`、`EdgeR` 改为可空；`backtest.TestPickOnAStoredSummaryMatchesPython` 固定 |
| 回测历史参照的数字 | 库里存的单元格多键或缺键 | 页面原样透传 | `backtest.Stats` 按固定字段重写 | 原样透传 | `backtest.Stats` 读入时保留原文、写出时原样写 |
| `backtest.start` 不是日期 | 配置错误 | 页面当「参数已变」 | 事实任务报错 | 抛 `ValueError` | 报错 |

## 重复实现的检索方法与结果（AC-2）

在仓库根目录执行：

```bash
grep -rln 'execport\|portfolio/analysis\|plan\.Calendar\|signalText' backend --include='*.go'
grep -rhoE '^func (\([^)]*\) )?[A-Z][A-Za-z0-9_]*' backend/internal --include='*.go' --exclude='*_test.go' | sed -E 's/^func (\([^)]*\) )?//' | sort | uniq -d
grep -rn '回调结束\|整理突破\|超跌企稳' backend/internal --include='*.go' --exclude='*_test.go'
grep -rln 'investment-assistant.json\|INVESTMENT_ASSISTANT_CONFIG' backend/internal --include='*.go' --exclude='*_test.go'
```

另用脚本列出出现在两个以上非测试文件里的中文字符串字面量。

结果与判定：

1. 第一条：无结果。
2. 同名导出函数：
   - 两个服务各自仓储层的 SQL 读写（`ActivePlan`、`CashFlows`、`Events`、`InsertEvent`、`LatestEarnings`、`LatestEquity`、`PlansByStatus`、`SplitEvents`、`Trades`、`UpdatePlan`、`WatchIndustries`、`SignalsOn`）：跨服务各读各的，不算重复业务函数。
   - `domain/indicators` 与 `domain/basis` 的 `Add`/`Sub`/`Mul`/`Sum`/`PriceValue`/`PriceText`：转发或参数类型不同的包装，运算只在 `basis`。
   - `Compare`/`Differences`/`Read`/`Render`（`research/shadow`、`marketdata/collectparity`）：两个对照工具比的是不同的产物。
   - 其余（`Date`、`Default`、`Int`、`Invalid`、`Load`、`New`、`Normalize`、`Parse`、`Plan`、`Run`、`Summarize`、`Targets`、`Text`、`TickerTrades`、`SignalStats`、各类型的方法）：同名不同职责。
3. 信号中文名只在 `domain/signals`；`domain/checkup` 里的两处是整句的信号说明模板。
4. 读配置只有 `platform/config`。
5. 重复的中文字面量：剩下的是 Python 里本来就分开且内容不同的表（成交结束原因、回测退出原因、卖出原因各有自己的键集）和单个常用词（「无」「通过」「数据不足」、错误提示）。

## 收尾时重跑（T28，2026-12-09）

同样四条检索：

1. 第一条：无结果。
2. 同名导出函数：比 T3 时多出的都来自本期新增的 `agent`、工具内部接口与客户端，是分层同名（handler / service / repository / client 各一个同名方法：`Account`、`Brief`、`Briefs`、`BriefRun`、`LatestBrief`、`PlanCard`、`PlanContext`、`RaiseStop`、`Settings`、`SignalsToday`、`Trade` 等）或不同类型、不同语义的函数（`pyapi.ParseDate` 按页面框架解析查询参数，`portfolio/service.ParseDate` 是 `date.fromisoformat`；`Build`、`Check`、`Name`、`ScriptFromEnv`）。`LatestOKRun` 在 `research` 与 `agent` 各一份，是两个服务各自读表（`agent` 的直读已在 `OWNERSHIP.md` 登记）。没有新引入的重复业务函数。
3. 信号中文名仍只在 `domain/signals`；`domain/checkup` 是整句说明模板。
4. 读配置仍只在 `platform/config`；新出现的 `agent/runtime/mcpconfig.go` 只是把变量名写进工具面的 env 文件。
