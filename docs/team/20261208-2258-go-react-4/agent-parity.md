# 端到端对照（AC-73、AC-74）

2026-12-09 在本机一次性库上执行。Python 与 Go 各用一个库（`p4_parity_py`、`p4_parity_go`），灌同一份 `contracts/mcp/seed.sql`，用同一批 `contracts/agent/fake_scripts/` 脚本驱动 `fake` 运行时。没有启动 Pi；Pi 目录与启动器是临时目录里的假文件。

## 命令

```bash
export INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p4
INVESTMENT_ASSISTANT_DATABASE_URL= PYTHONPATH=. $PY -m scripts.contracts.agent_parity chat
INVESTMENT_ASSISTANT_DATABASE_URL= PYTHONPATH=. $PY -m scripts.contracts.agent_parity brief
```

脚本自己编译 Go 服务（`-tags fakescript`）、起停进程、建删两个库；有差异时非零退出。

```mermaid
flowchart LR
  S[同一份种子与脚本] --> P[Python :8798] --> PDB[(p4_parity_py)]
  S --> G[gateway :8790] --> A[agent / portfolio / research] --> GDB[(p4_parity_go)]
  PDB --> C{逐项比较}
  GDB --> C
```

## 对话链路：0 差异，退出码 0

流程：保存设置 → 新建对话 → 读工具回合（`chat_tools`）→ 写工具回合（`chat_writes`：预览、写入出入金、记成交、加关注）→ 取消回合（`chat_cancel`，收到第一段文字后按取消）→ 读对话页、对话列表、第一条调用结果。

| 比较项 | 结果 |
| --- | --- |
| 设置、新建对话、对话页、对话列表、调用结果的状态码与响应体 | 相同 |
| 三个回合的 SSE 事件序列（13 / 11 / 4 条） | 相同 |
| 全部 `v3_*` 表（含 `v3_chats`、`v3_chat_messages` 6 行、`v3_tool_calls` 7 行及被写的业务表） | 相同 |

## 简报链路：0 差异，退出码 0

Python 直接调 `run_brief_session`，Go 用 `agent brief run --session 2026-11-04`（portfolio、research 在跑）。返回结果与全部 `v3_*` 表相同，其中 `v3_briefs` 1 行、`v3_tool_calls` 6 行、`v3_verdicts` 1 行、`v3_holding_reviews` 1 行。

## 抹平与没有比较的部分

- 去掉自增 `id`。
- 本次运行产生的时间戳记为 `<ts>`（种子里的历史时间照常比较）、`elapsed_seconds` 记为 `<elapsed>`、随机的 `chat_id`（含派生的 `agent_session`）记为 `<id>`。
- **比 AC-73 字面多排除一项**：当一条工具结果本身含本次运行的时间戳时，它的 `result_sha256` 必然不同，不比较（对话 7 条里 3 条、简报 6 条里 4 条）；这些行的 `result` 本体在抹平时间后仍逐字段比较，`truncated` 照常比较。其余行的哈希逐字节相同。不含时间戳的结果的哈希一致性另由 `v3_tool_calls` 快照测试覆盖（AC-61）。
