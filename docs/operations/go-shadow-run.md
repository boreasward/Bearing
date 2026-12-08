# 影子运行（`ia shadow-run`）

把同一份数据库 dump 还原到两个一次性库，Python 与 Go 在同一个时刻各跑一次事实任务（都不采集），比对两边写出的全部结果。它回答的问题是：**换成 Go 之后，同样的输入会不会得出不同的简报、体检、信号和计划复查。**

```mermaid
flowchart TD
  D[pg_dump -Fc 文件 + 交易日] --> P[(p3_shadow_py)]
  D --> G[(p3_shadow_go)]
  P --> PY["Python run_facts<br/>scripts/shadow/py_facts.py"]
  G --> GO["Go research/facts"]
  PY & GO --> C[internal/research/shadow 比对]
  C --> R[report.md：每类条数与字段级差异]
  C --> X[删掉两个库]
```

## 前提

- 本机有一个监听 `127.0.0.1:55433` 的一次性 PostgreSQL（起法见 [`contracts/README.md`](../../contracts/README.md)），`pg_dump`、`pg_restore` 在 `PATH` 里。
- 一个装好项目依赖的 Python（下面写作 `.venv/bin/python`）。
- 以下命令在仓库根目录执行。

## 用法

```bash
cd backend && go build -o ../.local/ia ./cmd/ia && cd ..
.local/ia shadow-run --dump <dump 文件> --session <交易日> --config <配置> --python .venv/bin/python
```

| 参数 | 含义 |
| --- | --- |
| `--dump` | `pg_dump -Fc` 导出的文件（只接受自定义格式） |
| `--session` | 要重放的交易日 |
| `--config` | 两边共用的 `investment-assistant.json`。不给就是默认值；**线上用了自定义配置时必须给**，否则比的是默认参数 |
| `--now` | 两边使用的时刻，默认下一个交易日纽约时间 09:00（那时 `--session` 是最近收盘的交易日，收盘后采的数据都可见） |
| `--with-backtest` | 另外两边各跑一次 `backtest-run`，比汇总与逐笔 |
| `--self-check` | 比对前人为把 Go 一侧的一个字段改掉（优先改一条信号的收盘价），确认工具报得出来；此时退出码是 1 |
| `--keep` | 保留 `p3_shadow_py`、`p3_shadow_go` 供查看（查完要自己删，下一次运行遇到同名库会拒绝） |
| `--server` | 一次性库服务器，默认 `postgresql://test@127.0.0.1:55433/workbench_test_p3`。库名只接受 `workbench_test_p<期号>` 或 `p<期号>_*`，命令自建的库沿用这个期号（默认值对应 `p3_*`） |
| `--out` | 报告目录，默认 `.local/shadow`；每次运行建一个新子目录 |

退出码：`0` 零差异；`1` 有差异；`2` 跑不起来（参数或地址不对、还原失败、某一侧出错、自检没报出改动）。

### 安全限制

- 只接受 `127.0.0.1` / `localhost` 端口 `55433` 上的服务器；两个库由命令自己建、自己删。
- 不读 `INVESTMENT_ASSISTANT_DATABASE_URL` 与 `PG*` 环境变量。
- 只接受自定义格式的 dump：纯 SQL 的 dump 由 `psql` 执行，里面一行 `\connect` 就能写进别的库。
- 两边都不采集、不推送 Discord、不启动 Pi。

## 用构造的输入跑一次

日线、财报日和资讯是真实从 Yahoo 取的，账户、计划、信号、行业与宏观数据是虚构的：

```bash
createdb -h 127.0.0.1 -p 55433 -U test p3_shadow_seed
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p3_shadow_seed go -C backend run ./cmd/ia migrate
.venv/bin/python scripts/shadow/build_input.py \
  --database-url postgresql://test@127.0.0.1:55433/p3_shadow_seed --out .local/shadow/seed.dump --backtest
dropdb -h 127.0.0.1 -p 55433 -U test p3_shadow_seed
.local/ia shadow-run --dump .local/shadow/seed.dump --session <上一步打印的交易日> \
  --config .local/shadow/seed.dump.config.json --python .venv/bin/python --with-backtest
```

`--backtest` 取 9 只股票的长历史，再把序列复制到股票池里别的代码名下，让回测有足够多的股票可重放而不必请求几百次。构造的配置把回测起点放近、允许一半股票缺数据。

## 怎么读报告

报告开头是抹平规则与「差异合计」，然后是汇总表：

| 类别 | 比什么 |
| --- | --- |
| 草稿简报 | `v3_runs.draft_md` 与草稿文件 `<session>.draft.md`，逐行 |
| 运行记录 | 本次 `v3_runs` 行：状态、错误、市场环境、因子、覆盖率、持仓 |
| 体检 | 本次 `v3_checkups`，按股票与角色 |
| 信号 | 全部 `v3_signals`（含后续涨跌），按股票、种类、交易日 |
| 计划、计划事件 | 全部 `v3_plans` 与 `v3_plan_events`（复查改过的价位和新写的记录都在里面） |
| 复查结论 | 命令结果里的 `review`：变化、没查成的股票、出错的计划 |
| 回测运行、回测逐笔 | 仅 `--with-backtest` |

差异一行写明类别、业务键、字段与两边的值，例如 `信号 KO trend_break 2026-12-04：close Python 60.10，Go 60.11`。「只在 Python / 只在 Go」是一边多了或少了一行。看某一类的条数是不是合理：条数为 0 的类别等于没有比。

### 抹平规则（只这些）

- 不比 `id`、`run_id`、`created_at`、`updated_at`、`started_at`、`finished_at`、`fetched_at` 这些列。
- 运行号（`v3-YYYYMMDDHHMMSS-<8 位十六进制>`）在任何文本里都写作 `<run_id>`。
- 数值按大小比（`60.1` 与 `60.10` 相同）；没有任何容差。字符串逐字比。

已知会出现差异、但不是计算错误的两处：体检或复查**出错**时写下的错误文字，Go 与 Python 各用自己的异常文字；观察记录的内部 id 两边算法不同（不进上面这些表）。遇到时看清楚确实只是错误文字，再决定。

## 合并后：用真实库 dump 连续跑 5 个交易日

这一步需要真实库的 dump，由用户自己执行；本仓库的任何脚本都不会连接真实库。dump 里有账户数据，只放在 `.local/`，用完删掉。

dump 的时刻决定能比到什么：**当天定时任务跑完之后**导出的 dump 里，当天的信号和计划复查已经写过，两边重跑时不会再写，只能比到草稿、体检、运行记录和已有的行。要连信号写入与计划复查一起比，按下面的顺序（每个交易日一次）：

1. 当天定时任务**开始之前**导出：`pg_dump -Fc -f .local/shadow/before.dump <真实库地址>`（只读操作）。
2. 还原到一次性库并只补当天的采集（不跑计算）：

```bash
createdb -h 127.0.0.1 -p 55433 -U test p3_shadow_seed
pg_restore --no-owner --no-privileges -d postgresql://test@127.0.0.1:55433/p3_shadow_seed .local/shadow/before.dump
set -a; . ./.env; set +a      # SEC_USER_AGENT、FRED_API_KEY；其中的数据库地址会被 --database-url 覆盖
.venv/bin/python scripts/shadow/build_input.py --collect-only --session <交易日> \
  --database-url postgresql://test@127.0.0.1:55433/p3_shadow_seed \
  --config <线上的 investment-assistant.json> --out .local/shadow/<交易日>.dump
dropdb -h 127.0.0.1 -p 55433 -U test p3_shadow_seed
```

3. 跑影子运行：

```bash
.local/ia shadow-run --dump .local/shadow/<交易日>.dump --session <交易日> \
  --config <线上的 investment-assistant.json> --python .venv/bin/python
```

4. 记下差异合计与各类条数；有差异就保留 dump 和报告，查清是哪一边的问题再继续计数。周末做一次 `--with-backtest`。
5. 删掉 `.local/shadow/` 里的 dump。

连续 5 个交易日零差异后，第 3 期的对照验收才算完成。

## 本期的结果（2026-12-07，交易日 2026-12-04，构造的输入）

| 类别 | Python 条数 | Go 条数 | 差异 |
| --- | --- | --- | --- |
| 草稿简报 | 2 | 2 | 0 |
| 运行记录 | 1 | 1 | 0 |
| 体检 | 8 | 8 | 0 |
| 信号 | 24 | 24 | 0 |
| 计划 | 5 | 5 | 0 |
| 计划事件 | 42 | 42 | 0 |
| 复查结论 | 1 | 1 | 0 |
| 回测运行 | 1 | 1 | 0 |
| 回测逐笔 | 8123 | 8123 | 0 |

`--self-check` 报出 1 处差异、退出 1。这次输入里当天没有新的买入信号（信号类比的是已有行与补上的后续涨跌，新信号的写入由场景用例 `job.full_day` 与金样覆盖）。

## 顺带发现的 Python 问题

`python -m investment_assistant.facts run` 在计划复查**有变化**时会在打印结果处报 `TypeError: Object of type date is not JSON serializable` 并以 1 退出；此时运行记录与草稿已经写好。定时任务（`daily/job.py`）直接调用 `run_facts`，不受影响。本期不改 Python 代码；Go 版 `ia facts run` 正常打印。
