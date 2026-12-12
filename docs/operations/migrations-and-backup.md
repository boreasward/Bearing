# 迁移与备份

库结构只由 `backend/migrations/*.sql` 定义，只有 `ia migrate` 改库结构（不用 gorm 的自动建表）。本文是 Go 版的迁移清单、备份与恢复、`ia migrate` 的用法和一次性测试库的起法。
每次迁移当时在真实库执行的步骤与记录（022 至 041），以及 Python 版 `migrate` 的写法，归档在 [archive/v3/operations/migrations-and-backup.md](../archive/v3/operations/migrations-and-backup.md)，不在本页重复。

## 迁移清单

迁移文件只增不改：已执行的文件不再编辑，改 schema 一律新增编号。业务表只追加，迁移不回填、不改写旧行（`021` 删除 A 股数据是唯一例外；`033` 整体删除 v2 的业务表）。当前共 41 个文件，`001`–`041`，都在 `backend/migrations/`。

| 编号 | 文件 | 内容 |
| --- | --- | --- |
| 001–015 | `001_market_signals.sql` … `015_signal_provenance.sql` | v1 与 v2 早期的表：市场信号、观察名单（`watchlist_items`）、运行报告（`job_reports`）、调度表、通知设置、`filings`、`us_research_*` 等；其中 v1 遗留的表由 022 删除 |
| 016–020 | `016_us_workbench.sql` … `020_review_expansion.sql` | v2 工作台 P0–P4：日线（`price_bars`）、资讯、财报日、资金快照、出入金、宏观、`agent_runs` 等 |
| 021 | `021_drop_ashare.sql` | 删除 A 股：`cn_*` 两张表、CN 观察名单行与研究卡、`ashares` 任务行 |
| 022 | `022_drop_v1_legacy.sql` | 删除 v1 遗留的六张表与对应调度行 |
| 023–031 | `023_screen_and_beijing_jobs.sql` … `031_five_layers.sql` | v2.2–v2.15：筛选、`data_fetch_runs`、`stage_runs`、计划时间线、成长闭环、每日工作流、可执行计划、账户与模拟交易、五层与 Agent 角色 |
| 032 | `032_v3_agent_first.sql` | v3：七张 `v3_` 表（`v3_runs`、`v3_candidates`、`v3_verdicts`、`v3_plans`、`v3_trades`、`v3_equity`、`v3_tool_calls`），只建表 |
| 033 | `033_drop_v2_tables.sql` | 删除 v2 的业务表：57 张表加 LangGraph 的四张检查点表（有就删）；保留 11 张事实表、`feature_flag_changes` 与七张 `v3_` 表。一个事务、全部 `IF EXISTS`、不用 `CASCADE`、可重跑；**有数据时有保护**，见下 |
| 034 | `034_v3_1_plan_line.sql` | v3.1：`v3_plans` 改造为计划线（状态、止损、复查进度、结果），一只股票最多一份有效计划（部分唯一索引），新建 `v3_plan_events`、`v3_holding_reviews`、`v3_cash_flows`、`v3_voids`、`v3_briefs`、`v3_chats`、`v3_chat_messages`、`v3_settings` |
| 035 | `035_v3_2_research_and_retro.sql` | v3.2：`v3_research` 与 `v3_research_events`；`v3_briefs` 加 `weekly_md`、`pushed_weekly_at` |
| 036 | `036_v3_2_1_tool_results.sql` | v3.2.1：`v3_tool_calls` 加 `result JSONB`（可空）与 `truncated`；历史行不回填 |
| 037 | `037_v3_3_rotation.sql` | v3.3：`v3_rotations` 与换仓相关的计划列（v3.5 起不再产生） |
| 038 | `038_v3_4_a_share.sql` | v3.4 的 A 股迁移（v3.4 已于 2026-11-19 撤销，文件按「只增不改」保留） |
| 039 | `039_drop_a_share.sql` | v3.3.2：撤销 A 股——`DROP SCHEMA IF EXISTS cn CASCADE` 与 038 加的表与列，四条约束恢复；**有保护**：038 加的对象里有数据或取值时报错中止 |
| 040 | `040_v3_5_watch_checkup.sql` | v3.5：关注名单列（`industry`、`chain_note`）、三个目标位与分批卖出的计划列、`v3_checkups`、`v3_signals` |
| 041 | `041_v3_6_backtest.sql` | v3.6：`v3_backtest_bars`、`v3_backtest_runs`、`v3_backtest_trades`；不改任何已有的表、行或约束 |

016–031 建出的业务表，除 033 的保留清单外都由 033 删除；033 已于 2026-11-06 在真实库执行，这些表已不在库里。LangGraph 的检查点表不是迁移建的，033 用 `DROP TABLE IF EXISTS` 一并删除。

`schema_migrations` 的记法没有变：Go 与 Python 两边共用这张账本表，混着跑不会重复执行。生产 PostgreSQL 16 运行在 GCP VM（监听 `127.0.0.1:5432` 与 Tailscale 内网 `100.123.74.78:5432`，`investment_assistant` 库账本已执行至 `041_v3_6_backtest.sql`），与物理 schema 一致。

## `ia migrate`

```bash
cd backend
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/ia migrate     # 或 backend/bin/ia migrate
```

- 连接串取自进程环境，没有时读仓库根的 `.env`（进程环境里已有的变量优先）；没有连接串时报错退出。
- 按文件名升序执行未记账的 `*.sql`；**每个文件与它的账本行在一个事务里**，某个文件出错时命令以非 0 退出、错误信息带文件名，该文件不留任何结果，之后的文件不执行。重复运行什么也不做。
- 成功时输出一行 `{"applied":[…],"count":N}`。迁移目录不存在时报错（不会当作「没有待执行的迁移」）。
- 命令**不接受任何参数**：没有状态或预演（dry-run）选项，多余的参数（例如 `--status`）直接报错、不执行迁移。要看哪些迁移待执行，只读查询 `SELECT filename FROM schema_migrations`，与 `backend/migrations/` 里的文件名对一遍。（Python 版的 `migrate` 会忽略参数、照样应用待执行的迁移，2026-11-20 对真实库误用 `--status` 当场执行了 041，见归档的记录。）
- **「未备份」拒绝**：`033_drop_v2_tables.sql` 待执行、且它要删的表里有任何一张存在并且有行时，命令一个文件都不执行，报错里列出有数据的表；先按下面做 `pg_dump` 备份，确认后设 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1` 重新执行。新建的空库不受影响。
- 新库从 001 一路执行到 041（038 与 039 在美股表上相互抵消），最终只剩保留的表。

## 备份与恢复

给真实库做任何迁移之前先备份，备份文件只放在仓库的 `.local/`（不入库；里面有账户数据）：

```bash
mkdir -p .local/backups
pg_dump -Fc "$INVESTMENT_ASSISTANT_DATABASE_URL" -f .local/backups/before-<编号>-<时间戳>.dump
shasum -a 256 .local/backups/before-<编号>-<时间戳>.dump
pg_restore --list .local/backups/before-<编号>-<时间戳>.dump | head -5     # 能读出目录才算备份可用
```

记下大小与 sha256。执行迁移：`ia migrate`（每个文件已是单事务）；执行后统计受影响表的行数并记录。切换到 Go 版时的备份是 [go-cutover](go-cutover.md) 第 1 步的一部分。

恢复：先停服务——生产 GCP VM 上停 PM2 进程（`pm2 stop ia-gateway ia-scheduler ia-agent ia-portfolio ia-research ia-marketdata`）并停用每日定时器（`sudo systemctl stop investment-assistant-go-daily.timer`），再执行：

```bash
pg_restore --clean --if-exists -d "$INVESTMENT_ASSISTANT_DATABASE_URL" <备份文件>
```

恢复会把库退回备份那一刻：之后写下的账本与计划记录会丢，所以恢复前先确认真的需要，并保留出问题那一刻的另一份 dump。

## 一次性测试库

数据库测试只在设置了 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 时运行（未设置时跳过），每个测试在独立 schema（`ia_test_<随机>`）中建表、结束后删除。**永远不要把它指向真实库**（它必须是本机 55433 端口上的一次性库，且只能带 host、port、dbname、user；测试从不使用 `INVESTMENT_ASSISTANT_DATABASE_URL`）。039 会 `DROP SCHEMA IF EXISTS cn CASCADE`，更不能指向真实库。

用本机 55433 端口上共用的一次性服务器：

```bash
createdb -h 127.0.0.1 -p 55433 -U test p<期号>_<名字>
export INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/p<期号>_<名字>
cd backend && go test -count=1 ./...
# 用完
dropdb -h 127.0.0.1 -p 55433 -U test p<期号>_<名字>
```

本机没有这样的服务器时，另起一套（Homebrew `postgresql@17`，`<dir>` 用一个临时目录；Unix socket 路径太长时启动会失败，所以用 `-k ''` 关掉 socket、只走 TCP；不加 `LC_ALL=C` 时服务会拒绝启动）的做法见 [backend/testdata/README.md](../../backend/testdata/README.md)。

要在一次性库里手工试命令（服务、`ia facts run` 等），同样先 `createdb`，再对它 `ia migrate`；起服务的脚本 `backend/scripts/dev.sh` 只认进程环境里显式给出的本机 55433 一次性库地址。
