# 事实任务与工具面

每天跑一次的**事实任务**（采集八族数据 → 给关注名单与持仓各算一份体检并记信号 → 复查计划 → 落一条运行记录和一份草稿文件，全程不调模型），和给模型用的 **MCP 工具面**（`agent mcp`，stdio JSON-RPC，brief / chat 两种模式）。本文是这两样的运维说明。

命令在 `backend/` 下用 `go run ./cmd/ia …` 跑，或用构建好的 `backend/bin/ia`（下面写 `ia`）。每日任务（`ia daily run`）把事实任务、简报会话与推送串起来，见 [daily-run.md](daily-run.md) 与 [go-daily](go-daily.md)；Go 版 agent 的运行见 [go-agent](go-agent.md)。
Python 版的原文（含迁移 032 的执行记录、真实库试跑与真实 Pi 冒烟的记录、各版工具的新增与改动流水）归档在 [archive/v3/operations/v3-facts.md](../archive/v3/operations/v3-facts.md)。

## 事实任务：两条命令

```bash
ia facts run                  # 跑一次：先经 marketdata 采集，再算体检、信号与计划复查，写运行记录与草稿
ia facts run --no-collect     # 跳过采集，直接用库里已有的数据算
ia facts run --trigger scheduled|manual_batch   # 写进运行记录与 data_fetch_runs，缺省 manual_batch
ia facts show                 # 打印草稿（数据库里最新一条运行的）
ia facts show --session YYYY-MM-DD
```

- `run` 的 stdout 是一行 JSON（`run_id`、`session`、`status`、`error`、`checkups`、`signals`、`draft_path`、`review`——当天的计划复查结果 `{changes, unchecked, errors}`；一份计划的复查失败只回滚它自己，不中断运行）。
- 采集经 `marketdata` 服务，所以要先起 `marketdata`（与 `research`）；生产 GCP VM 上这些服务由 PM2 保活（见 [deploy/pm2/README.md](../../deploy/pm2/README.md) 与 [go-daily](go-daily.md)）。

退出码（两个子命令同一套）：

| 退出码 | 含义 |
| --- | --- |
| 0 | `run` 的运行记录 `status=ok`；`show` 打印出草稿 |
| 1 | `run`：运行记录 `status=error`（目前唯一来源是基准日线缺失）；`show`：查无运行记录 |
| 2 | 数据库不可用（stderr 有原因，不写任何记录） |

`v3_runs` 只追加：重复跑产生新的运行记录；草稿文件按交易日命名，同一交易日最新的运行覆盖文件内容。

## 回测的两条命令（v3.6）

同一个入口还有两条手动命令，不进每日任务、不占运行锁、不写 `price_bars`（说明、耗时、退出码与运行报告的读法见 [backtest.md](backtest.md)）：

```bash
ia facts backtest-fetch [--only-missing]   # 经 marketdata 补回测的日线与行业分类（联网、耗时长；--only-missing 接着中断的地方跑）
ia facts backtest-run                      # 用已补的日线重放买入信号并汇总（不联网）
```

退出码：`backtest-fetch` 跑完是 0（有股票取不到也是 0，清单在最后一行 JSON 的 `failed`）；`backtest-run` 的运行 `done` 是 0；回测失败（迁移 041 没执行、取不到日线或重放出错的股票超过池的 10%、SPY 没有日线、`marketdata` 不可达等）是 1，stderr 写「回测失败：原因」；数据库不可用是 2。

## 草稿文件在哪

按优先级取三处之一：配置键 `v3.briefs_dir`（见下）→ 环境变量 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 下的 `briefs/` → 都没设时仓库本地 `.local/v3/briefs/`。生产 GCP VM 设 `INVESTMENT_ASSISTANT_RUNTIME_BASE=/var/lib/investment-assistant`，草稿落在 `/var/lib/investment-assistant/briefs/<交易日>.draft.md`（macOS 本机落在 `~/Library/Application Support/investment-assistant/briefs/<交易日>.draft.md`）。

草稿是十个章节的简报去掉 agent 部分的宿主版（章节见 [daily-run.md](daily-run.md)，草稿显示九个标题）；标题下写明「二次确认未完成」，页脚含「金额单位美元」。基准（SPY）当日日线缺失时，运行记录 `status=error`、退出码 1，草稿只剩标题、缺失原因与页脚；此时若有持仓，第一行写「今天无法检查止损」（这是设计好的错误路径，不是崩溃）。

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
| `signals` | 空对象 | v3.5：覆盖信号定义里的阈值，键是 `SignalParams` 的字段名（Go 版在 `backend/internal/domain/signals`）；缺省即 spec 的取值 |
| `tool_result_max_bytes` | 524288 | v3.2.1：工具结果留存的字节阈值配置；可选范围 65536–8388608；结果写入由工具面完成 |

`workbench.total_cap`（总仓位上限）不在 `v3` 节：v3.5 起缺省 0.8（v3.3 起 0.6、原 1.0），范围 (0, 1]，见 [getting-started.md](../getting-started.md)。

### `backtest` 配置段（v3.6）

回测的参数在配置文件的 `backtest` 段（与 `v3` 并列），键全部可选，缺省即 spec 的固定取值（示例见 `config/investment-assistant.example.json`）。日期是 `YYYY-MM-DD` 字符串；有效期用 `v3.valid_sessions`，信号参数用 `v3.signals`，不在这一段重复。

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

## 工具面：`agent mcp`

工具面是 `agent` 同一个可执行文件的子命令，由 Pi 按每个工作目录下的 `.pi/mcp.json` 启动，一般不用手工运行（参数、env 文件与超时见 [go-agent](go-agent.md#agent-mcp)）：

```bash
agent mcp --session 2026-11-05 --mode brief --agent-session <会话编号> --env-file <workdir>/.pi/ia.env
```

一个进程服务一个交易日、一种模式。交易日与数据截止时点在进程启动时固定，模式与会话编号由宿主传入，模型改不了；提供方与模型 id 只由宿主传入，不进任何仓库文件。

- **32 个工具**：简报模式 21 个，对话模式 32 个。多出的 11 个只在 `chat` 模式可用：`record_trade`、`record_equity`（对账）、`record_cash_flow`、`confirm_stop_order`、`raise_stop`、`cancel_plan`、`void_record`、`watchlist_add`、`watchlist_remove`、`ensure_data`，以及 `get_backtest_reference`。页面「工具」面板分四组：读 17、计划 8、账本 4、关注 3。
- **`get_backtest_reference`**（仅对话模式）：入参 `kind`（`pullback_end` / `range_breakout` / `oversold_base`，必填）与可选的 `ticker`、`regime`（`risk_on` / `neutral` / `risk_off`）、`industry`；给了 `ticker` 就按它的行业与当天的市场环境查，否则按给的 `regime` 与 `industry` 查。返回用的分组层级（写明回退到了哪一级）、次数、胜率、每笔平均 R、盈亏比、比对照高多少、样本数与回测截止日；没有回测结果、信号参数已变或样本不足时写明原因（`status` 为 `no_run` / `stale_params` / `insufficient`）。它只是历史参照：`agent/playbook.md` 写明只在对话里用户问到时读，不作为二次确认的依据。
- **v3.5 的工具面**：读工具有 `get_watchlist`（名单一览）、`get_checkup`（单只股票的体检，没有存下的就现算、不写库）、`get_signal_stats`（按信号类型汇总的计分）；`watchlist_add` 带 `industry`、`chain_note`；`get_positions` 每行有 `stage` 与 `next_target`。`save_plan` 的入参只有 `ticker`、`thesis`、`invalidation`、`entry_type`、`counter`、`refs`：价位与股数由宿主按买入信号算（`compute_plan_levels` 返回入场区间、止损、三个目标位及来源、股数、风险与「钱不够」），带 `levels`、`stop`、`target1..3`、`shares`、`quantity`、`max_hold_sessions` 被拒绝。
- 计划是跨天的一条线：`v3_plan_events` 里每次变化一行；带 `request_id` 的写工具先复述、`confirmed` 为真才写、按 `request_id` 幂等。
- 每次调用（含出错的）写一行 `v3_tool_calls`（`agent_session`、`mode`、参数、结果哈希、`result` 与 `truncated`）。成功 payload 照存（列表、null 等 JSON 值也是；显式 null 存为 JSONB null，没提供 result 键才是 SQL NULL）；失败存 `{"error": …}`，有 `detail` 一并存。按 UTF-8 JSON 字节数判断，超过 `v3.tool_result_max_bytes`（缺省 524288）只存 `{"truncated": true, "bytes": n}` 且 `truncated` 为真；agent 仍收到完整信封，`result_sha256` 仍按完整成功 payload 算，错误调用哈希为空。记录写失败仍返回工具结果（`call:0`）。
- 页面以 SSE start 帧的 `agent_session` 与 `call:N` 读取已保存结果；解析不到显示「调用已完成，结果不可追溯」，迁移 036 之前的行（SQL NULL）显示「这次调用早于 v3.2.1，没有保留结果」。

运维上的两条要求：

1. **服务指向的库要有事实表，不能只有 `v3_` 表**：按完整迁移链（`backend/migrations/` 的 001–041）建库即可，见 [migrations-and-backup.md](migrations-and-backup.md)。
2. **`agent mcp` 要能连上库、`portfolio` 与 `research`（`ensure_data` 还要 `marketdata`）在运行**：连不上库时启动即退出，写工具靠 `portfolio`、读工具靠 `research`。`.pi/mcp.json` 与 `ia.env` 由 `agent` 在每轮对话或每次简报尝试开始时写、结束时删，不用手工配置，也不依赖工作目录。
