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

固定种子数据上，Python 服务（经 `create_app()`）对 21 个 GET 的响应：19 个页面接口加两种 404。React 测试与 Go 接口对照读它们。

```bash
.venv/bin/python -m scripts.contracts.export_http
```

种子复用 Python 测试的构造函数（`tests/seed_support.py` 的参考账户：AAA、CCC 两只持仓及复查结论），另加一条行情运行记录、关注股 MSFT 及当天体检与信号、一个待成交的 NVDA 计划、两份简报、运行时设置（`fake`）、一个对话和一次回测。导出时页面接口的时钟固定在种子时刻（2026-11-05 03:30 UTC），配置文件与 Pi 目录是临时生成的，页面鉴权关闭，非回环出站连接一律拒绝，所以结果与运行日期和本机配置无关。

文件名是 `<方法>_<去掉 /api/ 的路径，/ 换成 _>.json`：

```json
{"request": {"method": "GET", "path": "/api/backtest/history", "query": {"ticker": "T0"}},
 "status": 200,
 "body": {}}
```

易变值抹平规则（只改字符串值，`null` 与数字保持原样）：

- 键名以 `_at` 结尾，或为 `generated_at`、`now` → `"<ts>"`；
- 整个值是 UUID 形状 → `"<uuid>"`（嵌在长文本里的不改）。

未导出：`/api/briefs/{session}`（形状同 `briefs/latest`）、`/api/chats/{id}` 与 `/api/chats/{id}/calls`（第 4 期迁对话时再补）。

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
