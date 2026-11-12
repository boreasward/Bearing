# v3 事实任务与工具面（v3 spec §15.6 第 1 步）

v3 第 1 步交付两样东西：每天跑一次的**事实任务**（采集八族数据 → 规则算名单 → 落一条运行记录和一份草稿文件，全程不调模型），
和给模型用的 **MCP 工具面**（`toolsurface/`，stdio JSON-RPC，brief / chat 两种模式）。本文是这两样的运维说明，
末尾附 2026-11-06 在真实库上的迁移 032 执行记录、各次试跑的实测耗时（含成功路径）与真实客户端冒烟的结论。

## 事实任务：两条命令

```bash
.venv/bin/python -m investment_assistant.facts run    # 跑一次：先采集，再算规则名单，写运行记录与草稿
.venv/bin/python -m investment_assistant.facts show   # 打印草稿（数据库里最新一条运行的）
```

- `run` 可加 `--no-collect`（跳过采集，直接用库里已有的数据算）与 `--trigger scheduled|manual_batch`
  （写进运行记录与 `data_fetch_runs`，缺省 `manual_batch`）。
- `show` 可加 `--session YYYY-MM-DD`；不给日期则取最新一条运行。
- `run` 的 stdout 是一行 JSON（`run_id`、`session`、`status`、`error`、`candidates` 条数、
  `draft_path`、`review`——当天的计划复查结果，`{'changes': […事件…], 'unchecked': [缺日线的持仓],
  'errors': [复查失败的计划及原因]}`；一份计划的复查失败只回滚它自己，不中断运行）。

退出码（两个子命令同一套）：

| 退出码 | 含义 |
| --- | --- |
| 0 | `run` 的运行记录 `status=ok`；`show` 打印出草稿 |
| 1 | `run`：运行记录 `status=error`（目前唯一来源是基准日线缺失，见下）；`show`：查无运行记录 |
| 2 | 数据库不可用（stderr 有原因，不写任何记录） |

`v3_runs` 只追加：重复跑产生新的运行记录；草稿文件按交易日命名，同一交易日最新的运行覆盖文件内容。

**`--market`（v3.4）**：`facts` 顶层有 `--market`（`us` 或 `cn`，缺省 `us`），写在子命令之前（`facts --market cn run`、`facts --market cn show`），进程启动即定下市场：连接落在该市场的表（`cn` 是 schema `cn`，没建时数据库不可用、退出码 2），日历、时区、基准、股票池与币种文字读该市场的档案，运行记录与草稿也是该市场自己的。美股不带参数时与以前逐字节相同（`tests/test_us_golden.py` 守护）。**A 股的数据来源与规则（阶段二）代码已落地**，见下文「A 股的事实任务」；**真实库还没有迁移 038 与 A 股数据，在上线步骤 R0–R3 完成（见 [daily-run.md](daily-run.md#a-股上线步骤-r0-到-r6需用户逐步授权未执行)）之前不要在真实库上手动跑 `facts --market cn run`**；`data.registry`、`derivation.indicators`、`toolsurface` 的 `--market` 同此。

## 草稿文件在哪

按优先级取三处之一：配置键 `v3.briefs_dir`（见下）→ 环境变量 `INVESTMENT_ASSISTANT_RUNTIME_BASE` 下的
`briefs/` → 都没设时仓库本地 `.local/v3/briefs/`。本机 `.env` 设了 `INVESTMENT_ASSISTANT_RUNTIME_BASE`，
草稿落在 `~/Library/Application Support/investment-assistant/briefs/<交易日>.draft.md`。
**A 股（v3.4）的草稿在这个目录下的 `cn/` 子目录**：`briefs/cn/<交易日>.draft.md`（文件名的交易日是上交所日历的交易日）（`cn/` 是美股目录的下一级，配置键 `v3.briefs_dir` 若设置，A 股也是它的 `cn/`）；简报会话与对话的工作目录在运行目录下的 `cn/` 里，美股的不动。`pi.lock` 仍是运行目录下的一把、不分市场。

正常草稿是十一段简报去掉 agent 部分的宿主版：今日操作（没有就不出现）、和昨天比变了什么（v3.2 含研究的变化）、
市场环境、持仓（含止损与下一交易日的操作）、待入场计划、研究（v3.2：观察中的研究每份一行；没有研究时整段不出现）、
规则名单（含连续天数与掉出名单）、账户、今天下不了结论的、页脚；标题下写明「二次确认未完成」，页脚含「金额单位美元」。基准（SPY）当日日线缺失时，
运行记录 `status=error`、退出码 1、无 traceback，草稿只剩标题、缺失原因与页脚；此时若有持仓，
第一行写「今天无法检查止损」（这是设计好的错误路径，不是崩溃）。

## "v3" 配置键与默认值

配置文件路径由 `INVESTMENT_ASSISTANT_CONFIG` 指定；`v3` 一节的键全部可选，缺省即 spec 冻结值：

| 键 | 默认 | 含义 |
| --- | --- | --- |
| `top_n` | 5 | 二次确认取名单前几只 |
| `collect_workers` | 6 | yfinance 系族（bars / news / earnings）的采集并发数 |
| `sec_workers` | 3 | SEC 系族（sec_filings / fundamentals / sector）的采集并发数 |
| `replay_sessions` | 20 | 形态因子回放的信号日个数 |
| `hold_sessions` | 5 | 每次触发的固定持有交易日数（回放窗口整体提前这么多天，保证每个样本结果完整） |
| `min_triggers` | 10 | 买入规则触发次数不足此值的，形态档位记 `insufficient` |
| `win_hi` / `win_lo` | 0.60 / 0.40 | 胜率上下限：胜率 ≥ `win_hi` 且平均收益为正记 `favorable`，胜率 ≤ `win_lo` 或平均收益为负记 `unfavorable`，其余 `neutral` |
| `min_group` | 3 | 行业组参与强度排序的最小样本数，不足记 `insufficient` |
| `sector_etfs` | QQQ、SMH、XLK、XLV、XLY、XLP、XLE、XLF、XLI、XLB、XLU、XLRE、XLC | 行业 ETF 集合 |
| `briefs_dir` | 空 | 草稿目录覆盖；空则按上面的优先级取 |
| `pending_cap` | 3 | v3.1：待入场计划上限，名额满时每天至多替换一份 |
| `valid_sessions` | 5 | v3.1：计划有效期（交易日），取代旧常量 `VALID_SESSIONS = 3` |
| `max_hold_default` | 20 | v3.1：最长持有缺省值（交易日）；可选范围 3–30 不变 |
| `trail_atr` | 3 | v3.1：移动止损的 ATR 倍数 |
| `brief_budget_minutes` | 20 | v3.1：简报会话总预算（分钟，含重试），见 [daily-run.md](daily-run.md) |
| `chat_turn_seconds` | 300 | v3.1：页面对话每轮时限（秒） |
| `research_sessions` | 20 | v3.2：研究有效期（交易日），发起或 `watch` 结论当天起算；可选范围 1–60 |
| `research_entry_atr` | 4.0 | v3.2：研究计划 agent 自报价位的入场下限倍数（最新收盘 − 该倍数 × ATR）；可选范围 2–8 |
| `retro_min_sample` | 10 | v3.2：规则检验每组的样本门槛，不足写「样本不足」；可选范围 1–100 |
| `daily_weekdays` | `[2, 3, 4, 5, 6]` | v3.2.1：下次运行推算的 ISO 星期（周一为 1），须为 1–7 的非空整数子集；JSON 数组载入后转为 tuple |
| `daily_hour` / `daily_minute` | 11 / 30 | v3.2.1：`Asia/Shanghai` 时刻；小时 0–23、分钟 0–59；须与 LaunchAgent 同步，见 [daily-run.md](daily-run.md) |
| `tool_result_max_bytes` | 524288 | v3.2.1：工具结果留存的字节阈值配置；可选范围 65536–8388608；结果写入由工具面完成 |
| `rotation_cooldown_sessions` | 5 | v3.3：换仓冷却的交易日数（半仓或全仓结论所在日到当天两端都算，不超过它即在冷却期内）；可选范围 1–20；未经验证 |
| `rotation_min_fill` | 0.5 | v3.3：「钱不够」的比例线（额度内股数不到不受限股数的这个倍数）；可选范围 (0, 1]；未经验证 |
| `rotation_fee_trades` | 20 | v3.3：手续费估计取最近几笔未作废成交的费用中位数（一来一回乘 2）；可选范围 1–200 |
| `rotation_horizons` | `[5, 10, 20]` | v3.3：换仓复盘对照的交易日时点；1–5 个递增整数、各在 1–60；JSON 数组载入后转为 tuple |

`workbench.total_cap`（总仓位上限）不在 `v3` 节：v3.3 起缺省 0.6（原 1.0），范围 (0, 1]，见 [getting-started.md](../getting-started.md)。

采集并发的实现是 `data.registry.run_adapter` 新增的 `workers` 参数：缺省 1，与改动前的逐个拉取完全等价，
旧调用不受影响；只有事实任务按 `collect_workers` / `sec_workers` 传入。

## A 股的事实任务（v3.4 阶段二）

`facts --market cn run` 在 A 股那套表上跑同一条流程：采集八族（股票池 → 日线 → 财报日 → 行业 → 宏观 → 新闻 → 公告 → 基本面，顺序见 `facts/collect.py::CN_DAILY_FAMILIES`，来源与备源见 [cn-data-sources.md](cn-data-sources.md)）→ 规则算名单（偏科技成长）→ 计划与持仓复查（含停牌、涨跌停、除权）→ 草稿（带「明天开盘前」与「提醒」）。美股的八族与 `DAILY_FAMILIES` 不变。

- **八族与美股的对应**：美股的 `fred`（利差）在 A 股是 `macro`（国债期限利差 `CN10Y2Y`，没有信用利差）；美股的 `sec_filings`（EDGAR 申报）在 A 股是 `announcements`（公告列表）；财报日、行业、基本面、新闻、日线、股票池各有 A 股自己的适配器。筛选补采（`collect_extra`，名单前几只的新闻、公告、基本面）同理。
- **股票池**：沪深 300 主板成分的快照（`.local/cn-workbench/universe/`），不是配置文件；没有快照时第一族会拉出第一份，读不出来的快照不会变成空名单。关注列表里不在沪深 300 的 A 股也会采集。
- **错误运行**：日历覆盖到期（「交易日历未更新到 {年} 年」）与基准（沪深 300）当天没有日线各写一条 `status=error` 的运行与错误草稿（退出码 1），原因与处理见 [daily-run.md](daily-run.md#a-股每日任务v34-阶段二)。
- **覆盖与提醒**：`coverage` 在 A 股多一个 `notices`（美股的 `coverage` 不加键）：交易日历核对一句、覆盖结束前不足 `calendar_warn_days` 天的提醒、股票池快照超过 `universe_stale_days` 天未更新；简报渲染成「提醒」段。
- **本机试跑前**：真实库先有迁移 038（`price_bars` 的 `prev_close` / `cash_dividend` 两列、公告表、停牌表、放宽的来源约束），否则采集写不进去，见 [migrations-and-backup.md](migrations-and-backup.md#038-与-v34-阶段二上线-r0-与-r1需用户授权未执行)。

### A 股的配置键（v3.4 阶段二）

写在配置文件的 `markets.cn` 下（`v3` 段与 `notify` 段）；没写的项用下面的缺省，美股忽略 `markets`、读基础配置。下面这些键在基础配置的 `v3` 里也认，美股的缺省保证美股行为不变（`tech_growth` 为空即没有这一层，`min_turnover` 缺省 5000 万美元，等于原来的常量；费率与两个天数美股不读）。

| 键 | A 股缺省 | 含义 |
| --- | --- | --- |
| `tech_growth` | 电子、计算机、通信、电力设备、医药生物、国防军工 | 偏科技成长的申万一级行业清单：属于清单的候选在「触发组先于形态组」之后、「形态档位」之前先排，只动排序不动筛选，理由行带「科技成长」；字符串列表（元素非空，列表留空就没有这一层），名字须与 `config/cn/sw_industry_names.json` 里的一级行业名逐字一致 |
| `min_turnover` | 300000000（3 亿元） | 流动性门槛：20 日均成交额不低于它（元，≥ 0）；美股缺省 5000 万美元（原常量） |
| `fee_commission_rate` / `fee_commission_min` | 0.00025 / 5 | 佣金费率（万分之 2.5）与每笔最低佣金（元），买卖两边都收 |
| `fee_stamp_rate` | 0.0005 | 卖出印花税（万分之 5），只在卖出一边 |
| `fee_transfer_rate` | 0.00001 | 过户费（十万分之 1），买卖两边 |
| `universe_stale_days` | 10 | 股票池快照超过这么多个自然日没更新，简报「提醒」里标出（≥ 1） |
| `calendar_warn_days` | 30 | 交易日历覆盖结束前不足这么多天，简报「提醒」里每天提醒（≥ 1） |
| `collect_workers` / `sec_workers` | 4 / 2 | 并发数：日线、新闻、财报日与公告各族用 `collect_workers`，宏观、基本面与行业用 `sec_workers`（美股的缺省是 6 与 3） |
| `sector_etfs` | 510300.SH、159995.SZ、515880.SH、159852.SZ、159819.SZ、515030.SH、515790.SH、159992.SZ | 行业 ETF 清单（八只） |
| `daily_weekdays` / `daily_hour` / `daily_minute` | `[1, 2, 3, 4, 5]` / 19 / 0 | 下次运行的推算与 LaunchAgent 要同步的时刻，见 [daily-run.md](daily-run.md) |
| `notify.page_base_url` | 空 | 非空时 A 股的推送摘要最后加一行页面链接 `<base>/#cn/today`；空则不加 |
| `notify.webhooks` | 空 | 与基础配置的 `notify.webhooks` 合并；A 股推送地址的取法见 [daily-run.md](daily-run.md#discord-通道)：先 `DISCORD_WEBHOOK_SIGNALS_CN` 环境变量 |

非法值（负的费率或门槛、空的 `tech_growth` 元素、小于 1 的天数）在加载配置时报错。示例见 `config/investment-assistant.example.json`。

## 并行期：与旧系统共用事实表

并行期已于 2026-11-06 结束，旧系统已移除（见 [roadmap](../roadmap.md) 第 5 步）；以下内容是并行期的记录。

旧系统（v2.15）在第 5 步下线前照常运行，v3 与它共用：

- **事实表**（日线、财报日、行业、宏观、资讯、申报列表、基本面）：两套系统各自的采集都往里追加新数据，不改不删旧行；
- **`data_fetch_runs`**：v3 的每族一行，`job = 'v3'`，`trigger` 为 `scheduled` / `manual_batch`；
- **七张 `v3_` 表**（`v3_runs` / `v3_candidates` / `v3_verdicts` / `v3_plans` / `v3_trades` / `v3_equity` / `v3_tool_calls`）：v3 专用，只追加，旧系统不读不写。

并发保护沿用族级 advisory 锁：v3 的采集与旧系统的采集同族不会同时拉取，后到的等先到的。旧系统每日任务的
运行窗口（北京时间 11:30–12:10）内不要手动跑 `facts run`。

## 工具面：怎么起、两个运维要求

一个进程服务一个交易日、一种模式、一个市场，stdio JSON-RPC：

```bash
.venv/bin/python -m investment_assistant.toolsurface \
  --session 2026-11-05 --mode brief --agent-session <会话编号> [--env-file .env] [--market us|cn]
```

`--market` 缺省 `us`；简报会话与页面对话生成的 MCP 配置（`<工作目录>/.pi/mcp.json`）会带上当前市场的 `--market <代码>`，所以工具面进程与调用方在同一个市场的表上读写；工具环境在创建时就钉住市场，之后的读写都在该市场里运行。

- 38 个工具（v3.3 起；v3.2 为 35 个）：25 个两种模式都有（读、算计划价位、保存结论与计划、计划线的延续 / 修订 / 持仓复查 /
  一句话总结、研究结论与读研究、换仓比较表与换仓结论）；`record_trade`、`record_equity`（对账）、`record_cash_flow`、`confirm_stop_order`、
  `raise_stop`、`cancel_plan`、`void_record`、`watchlist_add`、`watchlist_remove`、`ensure_data`、
  `start_research`、`drop_research`、`withdraw_rotation` 十三个只在 `chat` 模式可用（`drop_research` 与 `withdraw_rotation` 页面也调它）。
  简报模式 25 个、对话模式 38 个（`tests` 里按 `tool_defs(mode)` 数得出）。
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

### A 股的工具面与 agent 材料（v3.4 阶段二）

工具仍是同样的 38 个，A 股下的差异（美股的返回与说明逐字不变，`tests/test_us_golden.py` 守护）：

- **工具说明按市场**：`tools/list` 在 A 股下，`get_market`、`get_filings`、`get_fundamentals` 三个工具用 A 股的说明文字（`toolsurface/dispatch.py::CN_DESCRIPTIONS`，前端 `tool-catalog.ts` 的同名句子逐字一致），其余工具的说明不变。
- **`get_market`**：A 股返回 `benchmark_ret20`（沪深 300 的 20 日收益）取代 `spy_ret20`；宏观只留国债期限利差（`CN10Y2Y`），并带 `credit_spread: {"status": "no_source", "note": "没有可取的数据源"}`。
- **`get_filings`**：A 股读公告表，返回 `{announced_on, title, category, url}`（只有标题，没有正文）；**顺序与美股不同**：A 股给最近 `days` 天里**最新的 20 条、新在前**，美股的申报列表是按申报日升序读出再取前 20 条（旧在前）。
- **`get_fundamentals`**：A 股多一个 `note`：写明「A 股口径：利润表与现金流量表为单季值；长期借款、应付债券等数据源没有的科目给空值」，没有数据时再加「没有基本面数据」；美股只有 `rows`。
- **`confirm_stop_order`**：确认挂单时在同一个事务里记下当时的持仓股数（`v3_plans.confirmed_stop_quantity`，两个市场都存，事件的 `after` 不带它）；A 股的复述与事件原因里写「条件单」，美股文字不变。
- **A 股的 agent 补充说明**：`agent/market-cn.md`（交易制度：T+1、条件单、每手 100 股、涨跌停与名单里的两个标注；数据的限制：公告与新闻只有标题、基本面单季值、没有信用利差、基准是沪深 300；简报与清单怎么读）接在 playbook 之后：简报会话的提示是「指令、playbook、A 股补充、当天任务头」，页面对话的第一轮是「playbook、A 股补充、用户的话」；美股的提示逐字节不变。`get_concept` 在 A 股下，对按美股措辞写成的 14 张概念卡多返回一个 `market_note`（`docs/knowledge/cn-notes/<卡 id>.md` 的内容）；原卡不动，版本号不变。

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
