# 架构设计：Go+React 第 4 期——去重、工具面、运行时与对话

完整的架构设计与实施计划在笔记库：

`/Users/chenjianrui/Library/CloudStorage/OneDrive-个人/笔记库/06-specs/go-react-migration/2026-12-08-Go+React 第 4 期 工具面与对话-plan.md`

它包含：设计概述、涉及的模块与文件、接口与数据结构、关键取舍与风险、测试策略、Global Constraints、Review Focus、执行顺序与依赖（标明可并行的 Task），以及 28 个 Task 的逐步说明。任务清单见同目录的 `tasks.json`（编号与 plan 一致）。本文只摘录编排者裁决和最关键的设计决定，细节以 plan 为准。

## 编排者对 PRD 5.1 的裁决（2026-12-08，用户授权编排者代为审批）

| 假设 | 裁决 | 落点 |
| --- | --- | --- |
| A1 `get_concept` 快照过期 | 接受默认 | 以当前 Python 重新导出的结果为准，放 `contracts/mcp/results/get_concept.json`；其余 31 个工具仍对 `tests/fixtures/tool_results/`（T12、T19） |
| A2 三个跨服务写工具 | **不采用默认，保持与 Python 相同的单事务原子性** | 每个工具由主表的归属服务开内部写接口、一个事务写完全部表：`save_verdict`、`watchlist_remove` 由 `research` 写（作废计划写 `v3_plans` / `v3_plan_events`，沿用已登记的 research 写计划表临时例外，补上这两种用途）；`save_plan` 由 `portfolio` 写（信号 `outcome` 写 `v3_signals`，新登记一条 portfolio 写 `v3_signals.outcome` 的临时例外）。事务边界、错误码与 Python 工具函数一致。**AC-65 改为验证原子性（中途出错整体回滚）**（T16、T18、T20）。spec §13.4 第 18 条按此修订，由编排者在 spec 里追加记录 |
| A3 两张表的归属 | 接受默认 | `v3_holding_reviews` 归 `portfolio`，`v3_verdicts` 归 `research`（T16、T18 登记） |
| A4 `fake` 脚本注入 | 接受默认 | 在对照脚本里给 Python 注入 fake 脚本（`scripts/contracts/fake_runtime.py`），不改 Python 源码（T12、T26） |

## 关键设计决定（摘要）

```mermaid
flowchart LR
  GW[gateway :8790] -->|简报·对话·设置| AG[agent :8794]
  AG -->|子进程| RT["Pi / fake"]
  RT -->|stdio| MCP["agent mcp"]
  MCP -->|"POST /internal/tools/{name}"| PF[portfolio]
  MCP -->|"POST /internal/tools/{name}"| RS[research]
  MCP -->|v3_tool_calls| DB[(一次性库)]
  AG --> DB
  PF --> DB
  RS --> DB
```

1. **工具逻辑放归属服务**：portfolio、research 各开一个通用内部接口 `POST /internal/tools/{name}`（请求带 `ctx`：session、cutoff_at、mode、origin、agent_session、known_refs），一次调用一个事务；`agent` 的 MCP 层只做参数校验、路由、记 `v3_tool_calls` 与 JSON-RPC。本地工具只有 `get_concept`、`save_summary`。
2. **读工具跟已移植的逻辑走**：行情类读工具与 `get_positions`、`get_agenda` 放 research（复用 `research/facts` 与已登记的直读 SQL），计划、账户、计划价位放 portfolio，不写第二份实现。
3. **`pi.lock` 与 Python 共用**：同路径（`briefs_dir` 的父目录）、同一种非阻塞 `flock`，持有者写进文件；跨语言互斥测试两个方向都有。
4. **工具面连的库由 agent 决定**：agent 为每次运行写私有 `.pi/ia.env`（0600，单引号字面量）交给 `agent mcp --env-file`，`agent mcp` 不读仓库根 `.env`，满足 AC-52。
5. **fake 脚本注入只在 build tag `fakescript` 下存在**，默认构建的 agent 选 `fake` 时只出 `start` + `done`（AC-47）。
6. **金样统一成一用例一文件**（分析侧现有格式），执行侧加 `fictional_account` 声明；一个导出入口 `export_golden.py`、一种读取方式 `platform/golden.Cases/One`，静态检查覆盖 `contracts/golden/` 全部目录。
