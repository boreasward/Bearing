# contracts

迁移到 Go + React 期间的「标准答案」。这里的文件全部由 `scripts/contracts/` 下的脚本从现有 Python 系统导出，Go 与 React 的测试读它们做对照。**不要手改产物**：Python 行为变了就重新导出，并在同一个提交里说明原因。

```mermaid
flowchart LR
  PY["Python 系统<br/>investment_assistant + migrations"] --> EX["scripts/contracts/"]
  EX --> C["contracts/"]
  C --> GO["backend 测试与对照"]
  C --> FE["frontend 测试"]
```

## 通用约定

- 在仓库根目录执行，用装好项目依赖的 Python（下面写作 `.venv/bin/python`）。
- 需要数据库的脚本只接受本机 55433 端口上的一次性库（`INVESTMENT_ASSISTANT_TEST_DATABASE_URL`，且只能带 host、port、dbname、user）；启动时会从进程环境里删掉 `INVESTMENT_ASSISTANT_DATABASE_URL` 和 libpq 的 `PG*` 覆盖变量，不会连到真实库。地址不符时脚本直接退出，不建任何对象。
- 脚本自建名为 `contract_<随机>` 的临时 schema，结束（含失败）时删除。
- 脚本自带的测试不在默认测试路径里：`.venv/bin/python -m pytest -q scripts/contracts`（数据库用例需要测试库变量）。

起一次性库（Homebrew `postgresql@17`，`<dir>` 用一个临时目录）：

```bash
initdb -U test -A trust -D <dir>
LC_ALL=C pg_ctl -D <dir> -o "-p 55433 -k '' -c listen_addresses=127.0.0.1" -l <dir>/log start
createdb -h 127.0.0.1 -p 55433 -U test workbench_test
export INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test
# 用完
pg_ctl -D <dir> stop
```

## 库结构：`schema/schema.json`

Python 迁移执行器在空 schema 里跑完 `migrations/*.sql` 后的目录快照。Go 测试 `TestMigrateMatchesPythonSchema` 用同一组查询生成同形结构逐表比较。

```bash
.venv/bin/python -m scripts.contracts.export_schema
```

格式：

```json
{"tables": {"<表名>": {
  "columns":     [["列名", "类型（含精度）", true, "默认值或 null"]],
  "constraints": [["约束名", "类型字母", "pg_get_constraintdef"]],
  "indexes":     [["索引名", "indexdef"]]
}}}
```

- 列按建表顺序，约束与索引按名字排序；第三列是「是否可空」。
- 定义里出现的临时 schema 名替换为 `{schema}`，所以重复导出结果不变。
- 新增迁移后需要重新导出。

## 接口快照：`http/`

固定种子数据上，Python 服务（经 `create_app()`）对 73 个 GET 请求的响应，另有空库的 19 个（`http/empty/`），以及对话与设置页的 24 个写请求（`POST_*`、`PUT_*`，见下面「agent 接口与工具面」）。React 测试与 Go 接口对照读它们。

```bash
.venv/bin/python -m scripts.contracts.export_http
```

种子复用 Python 测试的构造函数（`tests/seed_support.py` 的参考账户：AAA、CCC 两只持仓及复查结论），另加一条行情运行记录、关注股 MSFT 及当天体检与信号、一个待成交的 NVDA 计划、两份简报、运行时设置（`fake`）、一个带两条消息与一次工具调用的对话和一次回测。导出时页面接口的时钟固定在种子时刻（2026-11-05 03:30 UTC，包括 `data.calendar` 读当前日期的地方），配置文件与 Pi 目录是临时生成的，页面鉴权关闭，非回环出站连接一律拒绝，所以结果与运行日期和本机配置无关。

文件名：最初的 21 份是 `<方法>_<去掉 /api/ 的路径，/ 换成 _>.json`；同一路径带其他参数的请求在路径后加 `__<标签>`（例如 `GET_plans__group_pending.json`、`GET_ledger__limit_abc.json`）。

```json
{"request": {"method": "GET", "path": "/api/backtest/history", "query": {"ticker": "T0"}},
 "status": 200,
 "body": {}}
```

| 范围 | 文件 |
| --- | --- |
| 最初 21 份（内容不变） | 19 个页面接口（今日、简报、计划与详情、关注与个股、信号统计、市场、账户、账本、复盘、回测三个、任务、设置两个、对话列表）与两种 404（`GET_plans_999999`、`GET_nope`） |
| 第 1 期参数 | `GET_plans__group_{holdings,pending,ended}`、`GET_retrospect__week`（`week=2026-11-06`）、`GET_backtest_reference__plan_id`（存在的计划） |
| 后续各期要读的三个 | `GET_briefs_2026-11-04`、`GET_chats_<id>`、`GET_chats_<id>_calls`（带 `agent_session` 与 `ref`）；前端对话历史页的夹具与网关转发测试用；第 4 期起由 Go 的 `agent` 实现并对照 |
| 校验与找不到 | 非法 `group` / `limit` / `week`（`20261106` 紧凑写法与 `abc`）、`GET_plans_abc`、`GET_backtest_reference__{no_params,plan_id_unknown}`、`GET_backtest_history__ticker_missing`、`GET_watchlist_NOPE`、`GET_{ledger,runs,retrospect}__limit_*` |
| 对话与简报页的边界（第 4 期） | `GET_{briefs,chats}__limit_*`、简报日期（`2026-13-01`、`2026-02-30`、`20261104`、`abc`、不存在的日期）、不存在的对话、`calls` 的各种 `ref`（前导零、非数字、全角数字、超大、别的对话、缺参数） |
| 整数解析 | `GET_ledger__limit_{abc,1_5,5_0,space_5,plus_5,05,empty}`：哪些写法算整数以 Python 的实际结果为准（`5.0`、` 5`、`+5`、`05` 通过，`abc`、`1.5`、空串 400），Go 的 `pyapi.QueryInt` 照这几份实现 |

易变值抹平规则（只改字符串值，`null` 与数字保持原样）：

- 键名以 `_at` 结尾，或为 `generated_at`、`now` → `"<ts>"`；
- 整个值是 UUID 形状 → `"<uuid>"`（嵌在长文本里的不改）；
- FastAPI 的校验错误（`error` 以 `invalid request:` 开头）在第一个空行处截断：空行之后是 Python 源文件的绝对路径与行号，属于导出时的检出目录，不是契约。Go 返回同样截断后的文字。

### 种子脚本：`http/seed.sql`

`export_http` 同时把种子写成确定性的 SQL 脚本，Go 测试在「全部 `migrations/*.sql` 之后执行它」得到与导出时同一份数据，不需要 Python。

- 每行一条显式列名的 `INSERT`，表按外键顺序、行按主键顺序，每个值都是 PostgreSQL 自己输出的文本加列类型的转换（`NUMERIC(18,6)` 的尾零、JSONB 的写法原样保留），末尾对每个自增列 `setval`。脚本里没有 schema 名，用 `search_path` 选 schema。
- 库时钟产生的时间戳（`DEFAULT clock_timestamp()`，每次导出都不同）：凡晚于种子时刻的 `timestamptz`，按先后顺序依次改写成种子时刻加 1 秒、2 秒……相同的值仍相同、仍晚于所有页面读取的截止时点，所以两次导出逐字相同。
- 灌种子之前，导出脚本把种子库里的 `DEFAULT clock_timestamp()` 换成 `statement_timestamp()`：同一行的 `created_at`、`updated_at` 各取一次墙钟时偶尔差 1 微秒，会让上面的编号整体错位。
- **导出时自检**：在另一个临时 schema 里跑全部迁移再执行刚生成的脚本，对它重新取一遍全部快照；与现场灌种子取得的快照有任何差异就以非 0 退出，一个文件都不写。

### 空库快照：`http/empty/`

只跑迁移、不灌种子时，19 个 GET 的响应（没有运行记录：需要运行的接口 `404 {"error":"no_run"}`；今日 `session:null`；复盘与回测退到日历上最近一个已收盘交易日，仍是 200 的空视图）。Go 服务在空库上对它们断言等价。

### 给临时上游灌同一份种子

对照 `gateway` 代理结果时，如果线上 Python 服务没在运行，用一次性库另起一个 Python 页面服务当上游：

```bash
createdb -h 127.0.0.1 -p 55433 -U test workbench_proxy
.venv/bin/python -m scripts.contracts.seed_disposable \
  --database-url postgresql://test@127.0.0.1:55433/workbench_proxy
HERMES_DASHBOARD_PORT=8797 INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_proxy \
  .venv/bin/python -m investment_assistant.api.server
```

脚本只接受本机 55433 端口上还没有任何表的库，跑 `migrations/*.sql` 后灌入与快照相同的种子。

## agent 接口与工具面

对话、设置页的写接口和 MCP 工具面的「标准答案」。两条导出命令（都需要 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`）：

```bash
.venv/bin/python -m scripts.contracts.export_http        # contracts/http/ 里的 POST_*、PUT_*（与 GET 快照同一次导出）
.venv/bin/python -m scripts.contracts.export_mcp_cases   # contracts/mcp/（tool_defs.json 与 writes/sequence.json 除外）
```

```mermaid
flowchart LR
  FS["agent/fake_scripts/*.json"] --> FR["scripts/contracts/fake_runtime.py<br/>注入 Python"]
  FS --> GF["Go fake 运行时<br/>-tags fakescript"]
  FR --> H["http/POST_*、PUT_*"]
  SEED["mcp/seed.sql"] --> M["mcp/ 各用例文件"]
```

### Pi 事件流：`agent/pi_events_expected.json`

`PiRuntime` 对每份事件流解析出的事件序列：`tests/fixtures/pi_events/` 的三份录制样本，加 `agent/pi_events/` 里手工写的边界行（坏行、非本层事件、工具结果里找 `call:N`、用量缺项、`stopReason=error` 无原因）。重新导出（不需要数据库）：

```bash
.venv/bin/python -m scripts.contracts.export_mcp_cases pi-events
```

Go 的测试用一个假的 Pi 可执行文件回放同样的文件并逐项比较。

### 假运行时脚本：`agent/fake_scripts/`

Python 与 Go 的 `fake` 运行时读同一批文件（手工维护）：

```json
{"delay_seconds": 0, "items": [
  {"kind": "text", "text": "看一下市场。"},
  {"call": "get_market", "args": {}},
  {"kind": "usage", "usage": {"input": 10, "output": 5, "total": 15}},
  {"kind": "done"}]}
```

语义是 `runtime/fake.py` 的 `FakeRuntime.run`：每项前查取消与超时、`delay_seconds` 每项前等待；`call` 项产生 `tool_start` → 调工具 → `tool_end(ref)`，信封带 `error` 时再补一条 `text`「[工具 失败] 原因」；没有终点事件时补 `done`。

| 脚本 | 用途 |
| --- | --- |
| `chat_tools.json` | 一轮对话：两个成功的读工具、一个被拒绝的调用、两段用量 |
| `chat_cancel.json` | 慢速长回答，用来在中途停止 |
| `brief_agenda.json` | 把 `mcp/seed.sql` 当天的议程逐项做完 |
| `chat_writes.json` | 一轮带写工具的对话（预览、出入金、成交、加关注），端到端对照用 |

Python 侧的注入不改 Python 源码：`fake_runtime.injected(runtime)` 在进程内替换 `api.routes.chats._runtime_for` 与 `runtime.settings.build`；工具调用的会话从宿主刚写好的 `<workdir>/.pi/mcp.json` 读（交易日、模式、`agent_session`）。

### 写请求快照：`http/POST_*`、`http/PUT_*`

每个请求跑在一个单独的库上：全部迁移 → `http/seed.sql` → 该文件的 `setup`。时钟固定在种子时刻，运行时目录、Pi 目录和 `pi` 可执行文件都是临时的（假 `pi` 对任何 `auth check` 回 `{"status":"missing"}`）。

```json
{"request": {"method": "POST", "path": "/api/chats/<id>/messages", "query": {}, "body": {"text": "…"}},
 "setup": ["UPDATE v3_chats SET read_only = TRUE"], "lock": "brief", "script": "chat_tools",
 "status": 200,
 "events": [{"event": "start", "data": {}}],
 "rows": {"v3_chat_messages": [], "v3_tool_calls": [], "v3_chats": []}}
```

- 改动追加表的 `setup`（清空消息、把运行记录改成失败）手工维护在 `agent/write_setups.json`：追加表守护测试扫的是 `scripts/` 里的 SQL 字面量，这些只作用于一次性快照库的语句和写序列的 `setup_sql` 一样放在数据文件里。
- `request.body` 是 JSON 请求体；非 JSON 体改记 `request.raw`；两者都没有表示不带请求体。`setup`、`lock`（请求时谁持有 `pi.lock`）、`script`、`cancel_after_text`（第一段文字到达后按停止）只在用到时出现。
- 响应是 SSE 时记 `events`，否则记 `body`。`rows` 是请求之后的表：`v3_chat_messages`、`v3_tool_calls` 只记本次新增的行，`v3_chats`、`v3_settings` 记全表；自增 id 与时间列不记。
- 前端测试的缺省应答只用 `GET_*`；写请求的快照是同一请求的多种分支，用到哪个由测试自己指定。

抹平规则（在 GET 快照规则之上）：32 位十六进制的新对话号 → `"<id>"`，由它派生的会话号 → `"chat-<id>-N"`，`elapsed_seconds` → `"<elapsed>"`；种子对话的固定 UUID 按 UUID 规则抹成 `"<uuid>"`，但 `agent_session` 里嵌着的保持原样。`v3_tool_calls.result_sha256` 与截断记录里的字节数**不抹**：Go 要算出同样的值。

### 工具面：`mcp/`

| 文件 | 内容 |
| --- | --- |
| `seed.sql` | `scripts/dev/export_tool_fixtures.py` 的种子（与 `http/seed.sql` 内容不同，所以单独一份），写法同 `http/seed.sql` |
| `results/get_concept.json` | 当前概念卡目录（`tests/fixtures/tool_results/get_concept.json` 落后于概念卡，其余 31 个工具以那批夹具为准） |
| `jsonrpc.json` | `[{"name","mode","lines":[请求行原文],"replies":[回复对象]}]`；`tools/call` 的回复里 `content[0].text` 是 JSON 文本，按解析后的值比较 |
| `refusals.json` | `[{"mode","tool","args","v3"?,"envelope"}]`：按文件顺序在同一个库上执行；`ref` 抹成 `call:N`；`v3` 是该条覆盖的 `V3Config` 字段 |
| `tool_calls.json` | `{"calls":[{"tool","args","tool_result_max_bytes"?}],"rows":[…]}`：这些调用写下的 `v3_tool_calls` 行（含截断与哈希） |
| `writes/sequence.json` | **手工维护**的写序列：`setup_sql` 与 `steps`（`name`、`mode`、`tool`、`kind`、`args`，个别步骤带自己的 `setup_sql`）；`kind` 是 `read` / `preview` / `write` / `replay` / `refusal` / `settle`（被拒但仍要落一笔信号结果） |
| `writes/expected.json` | 每步的信封与改动过的表（`v3_verdicts`、`v3_signals`、`v3_plans`、`v3_plan_events`、`v3_holding_reviews`、`v3_briefs`、`v3_trades`、`v3_cash_flows`、`v3_equity`、`v3_voids`、`watchlist_items`；行的写法同 `writes/`） |

除 `seed.sql` 外都在「全部迁移 + `seed.sql`」的库上取得，会话时区 UTC，交易日 2026-11-04、数据截止时点 2026-11-05 03:30 UTC。`writes/sequence.json` 里每种模式用一个固定的会话号 `parity-<mode>`，所以步骤可以用 `call:N` 引用本会话先前的调用。

### 端到端对照：`scripts/contracts/agent_parity.py`

Python 与 Go 在两个一次性库（`p4_parity_py`、`p4_parity_go`，种子 `mcp/seed.sql`）上用同一批脚本跑同一条链路，比较响应、SSE 事件序列与全部 `v3_*` 表；有差异非零退出，结束删库。不启动 Pi。

```bash
.venv/bin/python -m scripts.contracts.agent_parity chat    # 保存设置、新开对话、读 / 写 / 取消三个回合
.venv/bin/python -m scripts.contracts.agent_parity brief   # 一次简报会话
.venv/bin/python -m scripts.contracts.agent_parity pages   # 对话面板页面对照（先在 web/、frontend/ 各 npm run build）
```

需要 8790–8794 与 8798 端口空闲、`go` 在 PATH 里（`pages` 还要 `node` 与系统 Chrome）。抹平规则：去掉自增 `id`；不早于本次运行开始的时间戳 → `"<ts>"`；`elapsed_seconds` → `"<elapsed>"`；32 位十六进制的对话号（含 `agent_session` 里的）→ `"<id>"`；结果里含本次运行时间戳的工具调用不比 `result_sha256`（结果本体抹平后照比），输出里写明有几条。

## 工具定义：`mcp/tool_defs.json`

`investment_assistant.toolsurface.dispatch.tool_defs` 的两组结果：`brief`（21 个）与 `chat`（32 个），顺序一致，每项 `{"name", "description", "input_schema"}`。不需要数据库和网络。

```bash
.venv/bin/python -m scripts.contracts.export_mcp
```

## Yahoo 参照：`yahoo/`

线上采集用的那套函数在导出时从 Yahoo 拿到的数据，Go 的 Yahoo 客户端与它逐项对照（见 [go-yfinance 对照](../docs/operations/go-yfinance-parity.md)）。需要联网；本机访问 Yahoo 要走代理时设 `HTTPS_PROXY`。不连数据库。

```bash
HTTPS_PROXY=http://127.0.0.1:1082 .venv/bin/python -m scripts.contracts.export_yahoo
```

| 文件 | 来源 | 内容 |
| --- | --- | --- |
| `bars_{NVDA,AAPL,KO,ARM}.json` | `bars.fetch_history` + `normalize_history` | 2016-01-01（ARM 自上市日）到最近一个已收盘交易日的日线：`{"ticker","start","end","last_session","exported_at","skipped":[日期],"bars":[{"date","open","high","low","close","adj_close","volume","split_factor"}]}`，价格与拆股系数是 6 位小数字符串 |
| `earnings.json` | `earnings.fetch_next` | `{"today","exported_at","items":{代码: 日期或 null}}`，`today` 是导出时的本机日期 |
| `news.json` | `news.fetch_yfinance` + `normalize_yfinance` | `{"exported_at","news_count":20,"items":{代码:[{"title","url","publisher","published_at"}]}}` |

财报日与资讯覆盖 10 只：`AAPL MSFT NVDA AMZN GOOGL META TSLA AVGO KO ARM`。这些数据随时间变化（复权价在分红后整段改写），所以导出后要尽快对照；全部股票取到才写文件，中途失败时旧文件原样保留。yfinance 的缓存写在仓库内被忽略的 `.local/yfinance-cache/`。

## 写操作对照：`writes/`

页面的 7 个写接口（成交、出入金、对账、作废、挂单确认、上调止损、取消计划）上 Python 与 Go 的对照。

| 文件 | 内容 |
| --- | --- |
| `sequence.json` | **手工维护**的操作序列：`setup_sql`（种子之外要补的行）与 `steps`（`name`、`path`、`body`、`expect_status`，预览与重放另标 `kind`）。成功执行的步骤时间字段全部显式 |
| `expected.json` | Python 跑完序列的结果（导出产物）：每步的状态码、响应体（`*_at` 抹平）和它改动过的表 |

```mermaid
flowchart LR
  SEQ["writes/sequence.json"] --> EXP["write_parity export<br/>Python · 临时 schema"]
  EXP --> EXPJ["writes/expected.json"]
  EXPJ --> GO["go test<br/>TestWriteSequenceMatchesPython"]
  SEQ --> GO
  SEQ --> CMP["write_parity compare<br/>两个一次性库双跑"]
```

```bash
.venv/bin/python -m scripts.contracts.write_parity export    # 改了序列或 Python 的写规则后重新导出
.venv/bin/python -m scripts.contracts.write_parity compare   # 建 p12_parity_py / p12_parity_go，Python 与 portfolio 进程各跑一遍
```

- 表内容指六张写入表（`v3_trades`、`v3_cash_flows`、`v3_equity`、`v3_voids`、`v3_plans`、`v3_plan_events`）按 `id` 排序后逐行的 PostgreSQL JSON 文本，去掉 `id`、`created_at`、`updated_at`；`expected.json` 只记每步改动过的表。
- 报错、预览和重放的步骤必须不改任何表，导出时与 Go 测试里都断言。
- `compare` 只接受本机 55433 的一次性库地址（取 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`），需要 `go` 在 PATH 里且 8793 端口空闲；两个对照库结束时删除，同名库已存在时直接拒绝。任何差异以非 0 退出。

## 每日任务命令行：`cli/daily/`

`python -m investment_assistant.daily` 的参数错误与帮助输出（`*.txt`），Go 的 `ia daily` 对照它们（只比 `error:` 之后的句子，用法行里的程序名两边不同）。导出：

```bash
.venv/bin/python -m scripts.contracts.export_cli_daily
```

## 金样：`golden/`

线上 Python 纯函数在固定输入上的结果，Go 的测试逐条比对。分析侧与执行侧同一种格式、同一个导出入口、同一种读取方式。

```bash
.venv/bin/python -m scripts.contracts.export_golden                    # 全部目录；不连库、不联网
.venv/bin/python -m scripts.contracts.export_golden --module rules     # 只导一个（可重复）
.venv/bin/python -m pytest -q scripts/contracts/test_export_golden.py  # 仓库里的文件与重新导出的一致
```

**格式**：一个用例一个文件 `golden/<目录>/<用例名>.json`。键排序、短对象一行、结尾换行，重复导出没有 diff；删掉或改名的用例不留旧文件。

```json
{"source": "导出它的 Python 函数", "case": "用例名（等于文件名）",
 "fictional_account": true,
 "input": {}, "output": {}}
```

- Python 抛 `ValueError` / `ArithmeticError` 的用例没有 `output`，改为 `"error": "异常文本"`。
- Decimal 写成 `str(Decimal)`（尾零与科学计数法原样），日期与时刻用 `isoformat()`。
- 不比对负零：`0 × 负数` 在 Python 是 `-0.0`，Go 的 decimal 没有负零；业务运算里不出现（金额取分得到的 `-0.00` 保留）。

每日任务用到的几组：`golden/notify/`（Discord 分段、重试与失败行为）、`golden/brief_discord/`（推送消息的拼装）、`golden/weekly/`（周报渲染）。它们同样由 `export_golden` 导出。

**账户数据**：金样不放任何真实账户数据。执行侧五个目录（`account`、`basis`、`plan`、`retrospect`、`targets`）的输入是代码里写死或固定种子生成的虚构账户，每个文件声明 `"fictional_account": true`；其他目录不声明。没有声明却出现账户字段（`cash_flow*`、`equity`、`positions`、`executed_at`、`realized_pnl`、`account`）的文件、以及在别的目录里声明虚构账户，都会让 `test_export_golden.py` 失败。

**用例写在哪**：`scripts/contracts/golden_cases/<目录>.py`，导出时自动发现（`_` 开头的是公用代码），模块的 `cases()` 返回上面格式的字典列表。执行侧是固定种子生成的用例加手写边界；分析侧输入取现有测试夹具与 `yahoo/` 的真实日线截取。`golden_cases/adapters.py` 一个模块写到 `golden/adapters/<数据族>/`（采集适配器对照）；`golden/collect/` 是采集记账（`data/tally.py`）的对照样本。名字与 `tests/fixtures/numbers_snapshot.json` 的键相同的用例，导出时顺带与旧值比对，不一致的打印出来（不改 snapshot）。

**读取**（`backend/internal/platform/golden`）：`golden.Cases(t, "<目录>", "<名字前缀>")`（前缀 `""` 是整个目录）或 `golden.One(t, "<目录>", "<用例名>")`，两个参数写字面量；一个都读不到时测试失败。每个金样文件都要有读取方：`TestEveryGoldenFileIsRead` 在 `backend` 的 `Test*` 函数里找这两种调用，漏掉任何一个文件就失败。

比较规则（`backend/internal/platform/golden`）：

| JSON 值 | 规则 |
| --- | --- |
| 字符串（Decimal 都写成字符串） | 逐字相等（`"1.50"` 与 `"1.5"` 不同） |
| 数字（Python 里本来是 float 或 int） | `Check`：相对误差 1e-9，两个都小于 1e-12 时视为相等；执行侧用 `CheckExact`：数值完全相等 |
| `null`、布尔、键集合、数组长度与顺序 | 严格相等 |

改动一个金样的值，或改动 Go 实现的舍入方式，对应的测试就会失败。改了 Python 的这些函数就重跑导出，再让 Go 跟上。

金样在 Go module（`backend/`）之外，`go test` 的结果缓存不跟踪它们；重新导出后要用 `go test -count=1 ./...`。

### `numbers_snapshot.json` 59 个键的去向

| 去向 | 键 | 数量 |
| --- | --- | --- |
| 本期重新导出为金样 | `agent.tools.indicators.{full_300,short_120_nulls}`、`plans.atr14.{constant_tr_2,flat_zero,fourteen_bars_none}`、`rules.precondition.{ok_none,insufficient_history,missing_signal_bar,adjustment_anomaly}`、`rules.evaluate.{abnormal_move,earnings_gap_down,earnings_gap_up,new_filing,plan_stop,plan_target,position_drawdown,trend_break}`、`regime.breadth.{eligibility_by_history,excludes_stale_ticker,new_high_and_low}`、`regime.sector_strength.{mixed,short_history_none,strong,weak}` | 24 |
| 归第 1+2 期执行侧（`execution/plan_levels.py` → `domain/plan`） | `plans.rule_levels.{half_up_rounding,ref100_atr3}`、`plans.size.{no_equity,risk_bound,single_cap,total_cap_no_room}`、`plans.validity.{regular_week,thanksgiving_week}` | 8 |
| Python 里已没有对应函数，无法重新导出（v2 代码在提交 `3a8a51e` 删除） | `monthly.month_return.{missing_snapshot,superseded_snapshot,with_flows}`、`monthly.month_return_v2.{ledger_endpoints,snapshot_fallback}`、`monthly.review_flag.{beating_spy_is_ok,loss_and_underperform}`、`monthly.sensitivity.drawdown`、`monthly.tier.boundaries`、`tracks.actual_track_v2.{closed_fill_basis,no_plan,not_executed_after_validity,open_lot,pending_before_valid_until}`、`discipline.evaluate.chase_above_entry_high`、`discipline.evaluate_v2.unplanned_buy`、`paper_fill.settle_day.{breakout_stop,next_open,zone_limit}.{gap_down,gap_up,in_zone}`、`screen.evaluate.{earnings_window,trigger_setup_illiquid_skip}` | 27 |

24 + 8 + 27 = 59。`screen.evaluate.*` 的筛选器与 `paper_fill` 一样已经删除，现存代码只剩几个指标函数（`derivation/indicators/screen_metrics.py`）。

## 带虚构账户数据的用例：`brief/`、`scenarios/`

需要整套账户行（数据库场景、简报视图）的对照放在这两处，数据全部是虚构的。Go 侧用同一个读取包：`golden.ContractCases` / `golden.ContractOne`。

| 目录 | 内容 | 导出 |
| --- | --- | --- |
| `brief/` | 简报排版：给定视图数据，渲染出的 Markdown（`brief.render.*`、`brief.error.*`）；简报分节 `split_brief` 的输入与结果（`brief.split.*`，给 `agent` 的简报页） | `.venv/bin/python -m scripts.contracts.export_brief_cases` |
| `scenarios/` | 数据库场景：用 Python 灌一个一次性 schema，存下灌好的行，跑一步 Python 并存下结果；Go 把同样的行载进自己的 schema，跑自己的那一步，结果要一样（体检与信号、计划复查、简报装配、事实任务、回测）。采集写库的两个场景（`collect.*`，`scripts/contracts/collect_scenarios.py`）同样如此，但输入是虚构的上游应答或写库行：`collect.writes` 跑九个数据族三轮，逐表比较写下的行与 `data_fetch_runs`；`collect.filing_texts` 用固定路径写公告原文，逐位比较 `content_hash` 与 `revision`（原文的本地路径计入哈希，只能这样比） | `.venv/bin/python -m scripts.contracts.export_scenario_cases`（需要 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`） |

行时间与随机 id 在导出时固定下来，重复导出没有 diff（`scripts/contracts/test_export_scenario_cases.py` 守着）。两边整条链路的端到端对照见 [影子运行](../docs/operations/go-shadow-run.md) 与 [采集对照](../docs/operations/go-yfinance-parity.md)。
