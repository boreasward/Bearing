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
