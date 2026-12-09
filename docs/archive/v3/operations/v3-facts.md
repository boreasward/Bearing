> 归档于 2026-12-09（v4 第 6 期）：本文描述 Python 版，Python 已从分支删除；Go 版见 [事实任务与工具面](../../../operations/v3-facts.md)。

# v3 事实任务与工具面（v3 spec §15.6 第 1 步）

v3 第 1 步交付两样东西：每天跑一次的**事实任务**（采集八族数据 → 规则算名单 → 落一条运行记录和一份草稿文件，全程不调模型），
和给模型用的 **MCP 工具面**（`toolsurface/`，stdio JSON-RPC，brief / chat 两种模式）。本文是这两样的运维说明，
末尾附 2026-11-06 在真实库上的迁移 032 执行记录、各次试跑的实测耗时（含成功路径）与真实客户端冒烟的结论。

> **v3.5 起本文写的流程已被取代**（2026-11-19，代码在 `main`，尚未上线）：事实任务不再「规则算出个股名单」，而是给关注名单与持仓各算一份体检并记信号（见 [daily-run.md](daily-run.md) 的「体检、信号与计划」）；工具面是 31 个；下文里的候选、前 5、名额、研究、换仓的说法与配置键是历史记录，只在明确标了「v3.5 起」的地方是现状。

> **v3.6 起多两条手动命令与一个工具**（2026-11-20，代码在 `main`；迁移 041 与两条命令的第一次真实运行、页面服务重载都已在 2026-11-20 完成，观察中）：`backtest-fetch`、`backtest-run`（见下一节）与对话模式的 `get_backtest_reference`；配置多一个独立的 `backtest` 段。

## 事实任务：两条命令

```bash
.venv/bin/python -m investment_assistant.facts run    # 跑一次：先采集，再算规则名单，写运行记录与草稿
.venv/bin/python -m investment_assistant.facts show   # 打印草稿（数据库里最新一条运行的）
```

- `run` 可加 `--no-collect`（跳过采集，直接用库里已有的数据算）与 `--trigger scheduled|manual_batch`
  （写进运行记录与 `data_fetch_runs`，缺省 `manual_batch`）。
- `show` 可加 `--session YYYY-MM-DD`；不给日期则取最新一条运行。
- `run` 的 stdout 是一行 JSON（`run_id`、`session`、`status`、`error`、`candidates` 条数（v3.5 起没有这一项，改为 `checkups`、`signals`）、
  `draft_path`、`review`——当天的计划复查结果，`{'changes': […事件…], 'unchecked': [缺日线的持仓],
  'errors': [复查失败的计划及原因]}`；一份计划的复查失败只回滚它自己，不中断运行）。

退出码（两个子命令同一套）：

| 退出码 | 含义 |
| --- | --- |
| 0 | `run` 的运行记录 `status=ok`；`show` 打印出草稿 |
| 1 | `run`：运行记录 `status=error`（目前唯一来源是基准日线缺失，见下）；`show`：查无运行记录 |
| 2 | 数据库不可用（stderr 有原因，不写任何记录） |

`v3_runs` 只追加：重复跑产生新的运行记录；草稿文件按交易日命名，同一交易日最新的运行覆盖文件内容。

## 回测的两条命令（v3.6）

同一个入口还有两条手动命令，不进每日任务、不占运行锁、不写 `price_bars`（说明、耗时、退出码与运行报告的读法见 [backtest.md](backtest.md)）：

```bash
.venv/bin/python -m investment_assistant.facts backtest-fetch [--only-missing]   # 补回测的日线与行业分类
.venv/bin/python -m investment_assistant.facts backtest-run                      # 重放买入信号并汇总
```

输出重定向到文件时命令的进度行是块缓冲的（命令退出前日志一直是空的），要看进度用 `.venv/bin/python -u -m ...` 运行。

退出码：`backtest-fetch` 跑完是 0（有股票取不到也是 0，清单在最后一行 JSON 的 `failed`）；`backtest-run` 的运行 `done` 是 0；回测失败（迁移 041 没执行、取不到日线或重放出错的股票超过池的 10%、SPY 没有日线等）是 1，stderr 写「回测失败：原因」；数据库不可用是 2。

## 草稿文件在哪

按优先级取三处之一：配置键 `v3.briefs_dir`（见下）→ 环境变量 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 下的
`briefs/` → 都没设时仓库本地 `.local/v3/briefs/`。本机 `.env` 设了 `INVESTMENT_ASSISTANT_RUNTIME_BASE`，
草稿落在 `~/Library/Application Support/investment-assistant/briefs/<交易日>.draft.md`。

（v3.5 起草稿是十个章节去掉 agent 部分的宿主版，章节见 [daily-run.md](daily-run.md)，草稿显示九个标题；下面是 v3.5 之前的十一段。）正常草稿是十一段简报去掉 agent 部分的宿主版：今日操作（没有就不出现）、和昨天比变了什么（v3.2 含研究的变化）、
市场环境、持仓（含止损与下一交易日的操作）、待入场计划、研究（v3.2：观察中的研究每份一行；没有研究时整段不出现）、
规则名单（含连续天数与掉出名单）、账户、今天下不了结论的、页脚；标题下写明「二次确认未完成」，页脚含「金额单位美元」。基准（SPY）当日日线缺失时，
运行记录 `status=error`、退出码 1、无 traceback，草稿只剩标题、缺失原因与页脚；此时若有持仓，
第一行写「今天无法检查止损」（这是设计好的错误路径，不是崩溃）。

## "v3" 配置键与默认值

配置文件路径由 `INVESTMENT_ASSISTANT_CONFIG` 指定；`v3` 一节的键全部可选，缺省即 spec 冻结值。v3.5 删除了 `top_n`、`pending_cap`、`replay_sessions`、`hold_sessions`、`min_triggers`、`win_hi`、`win_lo`、`max_hold_default`、`trail_atr`、`research_sessions`、`research_entry_atr`、`rotation_cooldown_sessions`、`rotation_min_fill`、`rotation_fee_trades`、`rotation_horizons` 十五个键（配置文件里还带着它们不会报错，载入时忽略）：

| 键 | 默认 | 含义 |
| --- | --- | --- |
| `collect_workers` | 6 | yfinance 系族（bars / news / earnings）的采集并发数 |
| `sec_workers` | 3 | SEC 系族（sec_filings / fundamentals / sector）的采集并发数 |
| `min_group` | 3 | 行业组参与强度排序的最小样本数，不足记 `insufficient` |
| `sector_etfs` | QQQ、SMH、XLK、XLV、XLY、XLP、XLE、XLF、XLI、XLB、XLU、XLRE、XLC | 行业 ETF 集合 |
| `briefs_dir` | 空 | 草稿目录覆盖；空则按上面的优先级取 |
| `valid_sessions` | 5 | v3.1：计划有效期（交易日），取代旧常量 `VALID_SESSIONS = 3` |
| `brief_budget_minutes` | 20 | v3.1：简报会话总预算（分钟，含重试），见 [daily-run.md](daily-run.md) |
| `chat_turn_seconds` | 300 | v3.1：页面对话每轮时限（秒） |
| `retro_min_sample` | 10 | v3.2：规则检验每组的样本门槛，不足写「样本不足」；可选范围 1–100 |
| `daily_weekdays` | `[2, 3, 4, 5, 6]` | v3.2.1：下次运行推算的 ISO 星期（周一为 1），须为 1–7 的非空整数子集；JSON 数组载入后转为 tuple |
| `daily_hour` / `daily_minute` | 11 / 30 | v3.2.1：`Asia/Shanghai` 时刻；小时 0–23、分钟 0–59；须与 LaunchAgent 同步，见 [daily-run.md](daily-run.md) |
| `watch_cap` | 30 | v3.5：关注名单上限；可选范围 1–200 |
| `signal_horizons` | `[5, 10, 20]` | v3.5：信号计分的交易日期限；必须是 (5, 10, 20) 的非空递增子集 |
| `signal_min_sample` | 10 | v3.5：信号汇总样本不足的线；可选范围 1–100 |
| `signals` | 空对象 | v3.5：覆盖信号定义里的阈值，键是 `analysis/signals.py` 里 `SignalParams` 的字段名；缺省即 spec 的取值 |
| `tool_result_max_bytes` | 524288 | v3.2.1：工具结果留存的字节阈值配置；可选范围 65536–8388608；结果写入由工具面完成 |

`workbench.total_cap`（总仓位上限）不在 `v3` 节：v3.5 起缺省 0.8（v3.3 起 0.6、原 1.0），范围 (0, 1]，见 [getting-started.md](../../../getting-started.md)。

### `backtest` 配置段（v3.6）

回测的参数在配置文件的 `backtest` 段（与 `v3` 并列），键全部可选，缺省即 spec 的固定取值（`config.py` 的 `BacktestConfig`；示例见 `config/investment-assistant.example.json`）。日期是 `YYYY-MM-DD` 字符串；有效期用 `v3.valid_sessions`，信号参数用 `v3.signals`，不在这一段重复。

| 键 | 默认 | 含义 |
| --- | --- | --- |
| `start` | `2016-01-01` | 信号从这天之后的第一个交易日起算 |
| `fetch_start` | `2014-07-01` | 日线取数起点；`start` 至少比它晚 480 天（保证第一天已有 320 根日线），否则载入时报错 |
| `hold_cap` | 252 | 成交后最多持有的交易日数，到了按收盘价卖出剩余部分（正整数） |
| `slippage` | 0.0005 | 买入和每笔卖出各扣成交价的这个比例；范围 [0, 0.01] |
| `min_sample` | 30 | 一组已结束且有 R 的成交笔数门槛，不足不给胜率与平均 R（正整数） |
| `control_per_year` | 4 | 对照组每只股票每个日历年抽几天（正整数） |
| `control_stop_atr` | 2.0 | 对照组止损在收盘下方几个 ATR（浮点数，大于 0） |
| `control_seed` | 20261120 | 对照组抽样的种子，同样的输入抽到同样的日子 |
| `max_fetch_failure` | 0.10 | 池里没有日线、或重放出错的股票占比上限，超过这次运行失败；范围 (0, 0.5] |
| `stale_days` | 90 | 最近一次运行的截止日距今超过这么多个自然日，提示重跑（正整数） |

其中信号参数、`slippage`、`hold_cap`、`control_stop_atr` 与 `v3.valid_sessions` 与最近一次运行记下的不一致时，计划与简报不再显示参照（见 [backtest.md](backtest.md) 的「什么时候要重跑」）。

采集并发的实现是 `data.registry.run_adapter` 新增的 `workers` 参数：缺省 1，与改动前的逐个拉取完全等价，
旧调用不受影响；只有事实任务按 `collect_workers` / `sec_workers` 传入。

## 并行期：与旧系统共用事实表

并行期已于 2026-11-06 结束，旧系统已移除（见 [roadmap](../../../roadmap.md) 第 5 步）；以下内容是并行期的记录。

旧系统（v2.15）在第 5 步下线前照常运行，v3 与它共用：

- **事实表**（日线、财报日、行业、宏观、资讯、申报列表、基本面）：两套系统各自的采集都往里追加新数据，不改不删旧行；
- **`data_fetch_runs`**：v3 的每族一行，`job = 'v3'`，`trigger` 为 `scheduled` / `manual_batch`；
- **七张 `v3_` 表**（`v3_runs` / `v3_candidates` / `v3_verdicts` / `v3_plans` / `v3_trades` / `v3_equity` / `v3_tool_calls`）：v3 专用，只追加，旧系统不读不写。

并发保护沿用族级 advisory 锁：v3 的采集与旧系统的采集同族不会同时拉取，后到的等先到的。旧系统每日任务的
运行窗口（北京时间 11:30–12:10）内不要手动跑 `facts run`。

## 工具面：怎么起、两个运维要求

一个进程服务一个交易日、一种模式，stdio JSON-RPC：

```bash
.venv/bin/python -m investment_assistant.toolsurface \
  --session 2026-11-05 --mode brief --agent-session <会话编号> [--env-file .env]
```

- **32 个工具（v3.6 起；v3.5 为 31 个，v3.3 至 v3.4 为 38 个）**：简报模式 21 个，对话模式 32 个（多出的 11 个只在 `chat` 模式可用：`record_trade`、`record_equity`（对账）、`record_cash_flow`、`confirm_stop_order`、`raise_stop`、`cancel_plan`、`void_record`、`watchlist_add`、`watchlist_remove`、`ensure_data`，以及 v3.6 的 `get_backtest_reference`；`tests` 里按 `tool_defs(mode)` 数得出）。页面「工具」面板分四组：读 17、计划 8、账本 4、关注 3。
  - v3.6 新增一个读工具：`get_backtest_reference`（仅对话模式）：入参 `kind`（`pullback_end` / `range_breakout` / `oversold_base`，必填）与可选的 `ticker`、`regime`（`risk_on` / `neutral` / `risk_off`）、`industry`；给了 `ticker` 就按它的行业与当天的市场环境查，否则按给的 `regime` 与 `industry` 查。返回用的分组层级（写明回退到了哪一级）、次数、胜率、每笔平均 R、盈亏比、比对照高多少、样本数与回测截止日；没有回测结果、信号参数已变或样本不足时写明原因（`status` 为 `no_run` / `stale_params` / `insufficient`）。它只是历史参照：`agent/playbook.md` 写明它只在对话里用户问到时读，不作为二次确认的确认或否决的理由（确认与否决仍只依据新闻、公告、财报日、基本面里的反证）。
  - v3.5 新增三个读工具：`get_watchlist`（名单一览）、`get_checkup`（单只股票的体检，没有存下的就现算、不写库）、`get_signal_stats`（按信号类型汇总的计分）；`watchlist_add` 加 `industry`、`chain_note`；`get_positions` 每行加 `stage` 与 `next_target`。
  - v3.5 去掉十个：`get_candidates`、`continue_plan`、`revise_plan`、`get_rotation_table`、`save_rotation`、`withdraw_rotation`、`start_research`、`conclude_research`、`drop_research`、`get_research`。`save_plan` 的入参只有 `ticker`、`thesis`、`invalidation`、`entry_type`、`counter`、`refs`：价位与股数由宿主按买入信号算（`compute_plan_levels` 返回宿主算好的入场区间、止损、三个目标位及来源、股数、风险与「钱不够」），带 `levels`、`stop`、`target1..3`、`shares`、`quantity`、`max_hold_sessions` 被拒绝（`invalid_argument`）；当天没有每日任务记在案的买入信号被拒绝（`no_signal`；`compute_plan_levels` 同样，所以名单与持仓之外的股票即使日线是信号形状也不能出计划）；确认之后 `save_plan` 因已有计划、财报、买不起或 `plan_blocked` 被拒时，当天的信号结果记 `unknown`（原因是拒绝的代码与说明），议程里算做完。简报模式下 `save_verdict` 与 `save_plan` 的范围是持仓、待入场计划与当天有买入信号的股票，读工具不受限。
  - 下面按版本记录的新增与改动里，v3.5 去掉的工具与行为不再有效（`continue_plan`、`revise_plan`、研究、换仓、名额与替换，以及计划的最长持有天数）。
  - v3.1 新增：`get_account`（账户视图）、`get_agenda`（当天待办）、`continue_plan`、`revise_plan`、
    `save_holding_review`、`save_summary`、`record_cash_flow`、`confirm_stop_order`、`raise_stop`、
    `cancel_plan`、`void_record`、`watchlist_add`、`watchlist_remove`。
  - v3.1 改动：`get_candidates` 每只加 `streak` / `has_active_plan` / `plan_id`，返回加 `dropped`；
    `get_positions` 换成计划线口径的持仓行；`get_plans` 改按状态 / 股票 / 计划编号过滤，每份带变化记录；
    `save_plan` 增加已有有效计划、名额与替换校验；`save_verdict` 的 veto 会作废待入场计划；
    `record_equity` 语义改为对账（返回差额）；`record_trade` 按计划线推进（买入返回止损单指令，
    卖完返回平仓结果）。
  - v3.2 新增：`start_research`（chat；用户写入：股票 + 论点建研究，先复述、`confirmed` 才写、
    按 `request_id` 幂等；该股票已有有效计划或观察中研究时拒并返回那份）、`conclude_research`（两模式；
    agent 写入：结论 `ready` / `watch` / `reject` 三选一带理由与反证；`watch` 带条件是用户写入，
    brief 模式带新条件被拒 `condition_needs_user`）、`drop_research`（chat + 页面；用户放弃）、
    `get_research`（两模式；按状态 / 股票 / 编号读研究，每份带变化记录）。
  - v3.2 改动：`save_plan` 的 `entry_type` 接受第四种 `pullback`；该股票有观察中且结论 `ready` 的研究时，
    保存成功后研究记 `planned`、计划记 `research_id`，名额检查只数 `research_id` 为空的待入场计划
    （替换受害者同理），agent 自报入场下限放宽到收盘 − `v3.research_entry_atr` × ATR；`revise_plan` 对带
    `research_id` 的计划用同一个放宽下限，待入场计划修订止损时同步 `initial_stop`；`get_agenda` 返回加
    `research`（待复看清单，计入完成判定），`free_slots` 只数规则计划，二次确认清单与替换候选跳过有观察中
    研究的股票；`get_candidates` 每只加 `has_research`（简报名单据此标「研究中」）；`compute_plan_levels`
    返回的 `entry_types` 四种；简报模式的范围从「名单前 N 只」扩成「名单前 N 只 ∪ 当天待办里的研究股票」
    （`scope_tickers`）。
  - v3.3 新增（spec §10）：`get_rotation_table`（两模式，读）、`save_rotation`（两模式，写）、`withdraw_rotation`（仅 chat，页面转发）。
    - `get_rotation_table(ticker)`：宿主算好的换仓比较表（候选 B 的名次、规则价位、计划风险，账户占比，每只可比持仓的占比、盈亏、止损距离、
      相对强度、行业档位、当天复查结论与半仓 / 全仓各自的账及换仓后 B 能买多少股，被排除的持仓，手续费估计，最近的换仓频率）。
      只在 B 在范围内、当天结论是确认、闸门判「钱不够」且可比较时给表；额度足够时拒绝并写「额度足够，直接出计划即可」，
      钱不够而不比较时拒绝并写原因代码与文案（`no_holding`、`compared_today`、`cooldown`、`incomplete`；对话模式不挡后两种）。
    - `save_rotation(ticker, verdict, reasons, holding_plan_id, weakness, counter, cost_response, refs, thesis, invalidation, entry_type, max_hold_sessions, request_id, confirmed)`：
      `verdict` 为 `hold` / `half` / `full`；**入参里没有任何股数、价位或金额字段**。继续持有写理由、反证与引用（引用必填）；半仓或全仓要选定一只可比持仓、
      `weakness` 与 `cost_response` 非空、引用里至少一次以 A 为参数的单只股票读取（`get_price_bars`、`get_indicators`、`get_news`、
      `get_filings`、`get_earnings`、`get_fundamentals` 任一），并在**同一次调用里**带 B 的 `thesis` 与 `invalidation`；A 只有 1 股时拒绝半仓。
      宿主算卖出股数（半仓 = 持仓 ÷ 2 向下取整、全仓 = 全部）与 B 的股数（A 按最新收盘卖出后的额度）、过一遍保存计划的拒绝条件，
      然后一个事务里写换仓记录、B 的待入场计划（`funded_by_rotation_id`）与 A 的换仓卖出指令，中途失败都不落库；
      B 只用宿主规则价位。简报模式同一交易日最多一行记录；对话模式未确认时返回复述（含「最近 N 个交易日已换仓 K 次」），
      确认写入必须带 `request_id`，按 `request_id` 幂等（同一 `request_id` 换了结论被拒绝）。
    - `withdraw_rotation(plan_id, request_id, confirmed, reason)`：撤回 A 上还没执行完的换仓指令，先复述、确认后写，按 `request_id` 幂等，B 的计划不动。
  - v3.3 改动：`get_agenda` 的确认项加 `rotation`（`short`、`compare`、`blocked`、`blocked_text`）并按它判完成（当天研究复看得出「可以出计划」的 `research` 项同样带 `rotation` 与 `reviewed`，完成判定与确认项一致），顶层加 `rotation`
    （`compared_today`、`last_session`）；`get_account` 加 `exposure`（`pct`、`cap`、`room`、`incomplete`）；`compute_plan_levels` 的 `sizing` 加
    `uncapped_shares`，返回加 `short_of_room` 与 `exposure`；`save_plan` 在「钱不够」时不再照常保存：该比较而还没有换仓结论 → `needs_rotation`；
    不比较 → `no_room` 加原因；当天已存「继续持有」→ `no_room: 仓位已到上限，比较后继续持有`；待办判为「钱够」而自报价位算出 0 股也拒绝
    （`no_room`，文案看起作用的那一项：总持仓写「仓位已到上限」，风险预算写「按风险预算算出 0 股，止损过宽或资金过小」，单只上限写「按单只上限算出 0 股」），不留 0 股的计划；换仓的 B 不接受自报价位；`revise_plan` 对换仓的 B 拒绝改价位（`rotation_levels_fixed`）；`continue_plan` 对换仓的 B 在
    A 的指令未执行完时仍按「待卖股数已卖出」算额度；`save_holding_review` 与持有到期都能取代换仓指令（记 `rotation_superseded`）；
    `record_trade` 的卖出推进换仓指令、没卖完时标「止损单数量待改」并返回 `stop_order_quantity`，买入后仓位占比高于上限时记一行偏差并返回
    `over_cap`；`confirm_stop_order` 在变化记录里写下当时的持仓股数并清掉数量待改标记；`get_plans` 的计划行加 `sell_quantity`、`rotation_id`、
    `funded_by_rotation_id`、`stop_quantity_stale`；`get_positions` 的下一步操作加 `kind = rotation_sell` 与 `sell_quantity`、`counterpart`、`stale_quantity`。
  - 计划是跨天的一条线：`v3_plan_events` 里每次变化一行；带 `request_id` 的写工具先复述、
    `confirmed` 为真才写、按 `request_id` 幂等。
- 交易日与数据截止时点在进程启动时固定，模式与会话编号由宿主传入，模型改不了；每次调用（含出错的）
  写一行 `v3_tool_calls`（`agent_session`、`mode`、参数、结果哈希；v3.2.1 起还保留 `result` 与 `truncated`）。
  `brief` 与 `chat` 都保留成功 payload（包括列表、null 等 JSON 值；显式 null 保存为 JSONB null，未提供 result 键才是 SQL NULL）；失败保留 `{"error": …}`，
  有 `detail` 时一并保留。按 UTF-8 JSON 字节数判断，超过 `v3.tool_result_max_bytes`（缺省 524288）
  只存 `{"truncated": true, "bytes": n}` 且 `truncated` 为真；agent 仍收到完整信封，
  `result_sha256` 仍按完整成功 payload 算，错误调用哈希仍为空。无法序列化的成功结果沿用
  `invalid_argument` 错误信封并记录该错误，不伪造字节数；记录写失败仍返回工具结果（`call:0`）。
- v3.2.1 的 `get_market` 追加 `calc_version`（来自运行记录的 `market.calc_version`，缺失为 null），
  工具集合、参数与模式划分不变。
- 提供方与模型 id 只由宿主以命令行参数传入，不进任何仓库文件（做法见 [pi-unattended.md](pi-unattended.md)）。

### Pi 引用与历史回放（v3.2.1）

`runtime/pi.py` 在 `tool_execution_end.result.content[]` 的文本项中依次查找第一份能解析成 JSON 且带合法 `call:N` 的信封，将引用写入事件 `ref`；非文本、空内容、非 JSON 或缺 ref 都跳过，找不到就留空，后续事件继续。`tool_start` / `tool_end` 的 `toolName` 去掉服务 `ia` 的 `mcp__ia__` 前缀，工具记录、前端注册表与占位卡统一用裸名。

页面以 SSE start 帧的 `agent_session` 与 call:N 读取已保存结果，不按事件顺序猜编号。解析不到显示「调用已完成，结果不可追溯」；calls 接口的 `result_available` 由 SQL `result IS NOT NULL` 计算，成功 JSON null 为 true、正常呈现查询 empty；迁移前的 SQL NULL 为 false，显示「这次调用早于 v3.2.1，没有保留结果」。历史卡画调用当时的快照，动作再读对象当前状态。录制事件测试不替代真实客户端验证；2026-11-09 真实 Pi 下已核对引用与刷新回放（`get_market · call:1`，工具名无前缀），见 [上线冒烟](local-service.md#v321-上线四步2026-11-09-已执行) 中核对。

实测得到的两条要求：

1. **`.pi/mcp.json` 的服务条目要加 `"cwd": <仓库根目录>`**：服务以 `python -m investment_assistant.toolsurface`
   启动，包必须可导入；venv 不把它 pip 安装进环境，靠 cwd 落在仓库根。
2. **服务指向的库必须有事实表，不能只有 032 的 `v3_` 表**：`core.tx` 在服务请求前会探测 7 张事实表
   （`core.schema.WORKBENCH_TABLES`：`price_bars`、`news_items`、`news_item_tickers`、`filings`、`earnings_dates`、
   `watchlist_items`、`macro_observations`，另查 `filings.accepted_at` 列），缺任意一张就判「数据库不可用」。这些表由迁移
   002、011、016、017、018 建出，按完整迁移链（001–033）建库即可；033 之后这 7 张表仍在。

## 迁移 032 的执行记录（2026-11-06，真实库）

- **备份**：任何改动之前先 `pg_dump -Fc` 全库备份到 `.local/v3/backup-before-032.dump`（约 15 MB；
  含明文令牌，留在 `.local/` 不入库、不上传、不共享）。
- **执行**：`.venv/bin/python -m investment_assistant.migrate` 输出
  `{"applied": ["032_v3_agent_first.sql"], "count": 1}`——只新建七张 `v3_` 表，不动任何旧表。
- **事件（如实记录）**：真实库的 `schema_migrations` 追踪表只记到 017，而物理 schema 早已是 v2.15 的最终
  状态（020–031 的表、约束、种子都在——v2.15 当时按惯例手动 psql 执行、从未写追踪行）。因此第一次
  `migrate` 先重放了 018 / 019（无害：`IF NOT EXISTS` 与同定义约束），随后在 020 的中间态约束上对
  合法存量数据失败（4 行 `mode='revise'` 的运行记录在 020 口径下不合法、在最终口径下合法，是旧系统
  11 月 4–5 日正常写入的），该事务整体干净回滚，零损伤、已逐项核对。
- **处理**：先做 020–031 最终状态的逐对象核对（44 张表、36 个索引、约束与种子全部一致），经用户授权把
  12 条追踪行（020–031）补进 `schema_migrations`，再跑 `migrate` 就恰好只应用了 032。此后真实库的追踪
  表与物理 schema 一致，`migrate` 入口可继续安全使用（[migrations-and-backup.md](migrations-and-backup.md)
  里「真实库从 018 起不走 migrate 入口」的告诫针对的就是这种不一致，已按上面的方式消除）。

## 真实库试跑记录（2026-11-06 上午，北京时间）

用户授权、真实网络、避开旧系统运行窗口，共三次 `facts run`：

| run_id | 耗时 | 结果 |
| --- | --- | --- |
| `v3-20261106013702` | 2 分 20 秒 | `status=error`：基准日线缺失：SPY: missing_signal_bar，退出码 1 |
| `v3-20261106014008` | 2 分 24 秒 | 同上 |
| `v3-20261106014836` | 3 分 04 秒 | 同上 |

- **采集本身全部成功**：bars 116/116 目标全部拿到；universe / earnings / sector 各 102–116；
  fred / news / sec_filings / fundamentals 全部 success。八族全量采集加前五只补采合计
  2 分 20 秒–3 分 04 秒，远低于 5 分钟目标（`collect_workers=6`、`sec_workers=3` 的实测口径）。
- **失败不在采集**：三次运行时数据源都还没有 2026-11-05 的日线（任何标的都没有；当时旧系统 11:30 的
  任务也还没跑，三次一致），规则链的第一条前置（SPY 当日必须有 bar）不成立，走的是上面的错误路径。
### 成功路径（2026-11-06 12:12，北京时间）

旧系统当天 11:30 的任务 11:48 跑完、数据源有了 2026-11-05 的日线之后，用户授权再跑一次：

| run_id | 耗时 | 结果 |
| --- | --- | --- |
| `v3-20261106041233-6f728de5` | 3 分 20 秒（含采集） | `status=ok`，交易日 2026-11-05，名单 20 只，退出码 0 |
| `v3-20261106041612-d9b8031a` | 约 1 秒（`--no-collect`） | `status=ok`，名单 20 只 |
| `v3-20261106041613-290eba3e` | 约 1 秒（`--no-collect`） | `status=ok`，名单 20 只 |

- `show` 打印出五个小节齐全的草稿；名单每行带规则理由，前 5 只（KDP、COST、EXC、FER、PDD）标「进入二次确认」；
  覆盖一节列出缺失项（日线缺 NXPI，财报日缺 IDXX、TXN，基本面缺 FER），全文没有「降级」。
- 三次运行的 `v3_candidates` 在 (ticker, rank, reason) 上完全一致（spec 验收 5）。
- 含采集的总耗时 3 分 20 秒，在 5 分钟目标内（spec 验收 1）。

## 冒烟记录（2026-11-06，真实 Pi 客户端）

- **一次性库**：真实 Pi 客户端（1.5.0）只拿到 `mcp__ia__get_candidates` 一个工具，调用后回复了种子里排名第一的
  代码 NVDA，`v3_tool_calls` 记下这次调用（`agent_session='smoke'`）。过程中确认了上面「工具面」一节的两条运维要求。
- **真实库**（成功路径之后）：同样的命令行指向真实库、交易日 2026-11-05、`brief` 模式，11 秒完成，只出现
  `mcp__ia__get_candidates` 一个工具事件，`stopReason=stop`，回复 `KDP`（与草稿第 1 名一致），
  `v3_tool_calls` 有 `agent_session='pi-smoke-20261106'` 的一行。另用 stdio 直接调了 `tools/list`（brief 15 个、
  不含 chat 专用工具）、`get_candidates`、`compute_plan_levels`（未记本金，`sizing.status=no_equity`）和一次非法代码
  （返回 `invalid_ticker` 错误信封，服务继续处理），均符合预期。
- 起服务的 shell 若是 zsh，转发多个代理变量时要按空格拆开（`${=VAR}`），否则 Pi 会把它们当成一个代理地址而启动失败。
