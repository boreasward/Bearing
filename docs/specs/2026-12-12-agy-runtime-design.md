# `agy`（Antigravity CLI）运行时接入设计

**日期**：2026-12-12  
**分支**：`feature/2026-12-12-接入agy运行时`

## 1. 背景与目标

生产环境原先仅配置了 `pi` 运行时（`xai / grok-4.7`），目前因 xAI 账号额度耗尽（HTTP 402）导致每日简报与线上对话均无法完成。宿主机 `gcp-vm` 已安装 Antigravity CLI `agy 1.5.30` 并完成 Google OAuth 登录授权，可调用 `Gemini 4 Neon` 系列模型。

本次目标是在 `investment-assistant` 中原生接入 `agy` 运行时，并在验收通过后发布至生产环境切换为 `agy / antigravity / gemini-4-neon-high`。

### 目标（Goals）
1. 在 `backend/internal/agent/runtime/` 新增与 `pi`、`fake` 并列的原生 `agy` 运行时，完整支持对话（多轮续接）与每日简报（无状态重试）。
2. 复用现有 `pi-guard` 进程生命线守护、`pi.lock` 跨服务互斥、`agent mcp` 工具面与审计落库（`v3_tool_calls` + `call:N` 引用提取）。
3. 精确收紧 `agy` 工具权限边界：开放 `ia` MCP 工具与联网搜索（`read_url` / `search_web`），禁用终端命令、文件写入、浏览器执行与敏感文件读取（含 `ia.env`）。
4. 支持设置页、`ia daily` CLI 与 `scheduler` 选择、校验和保存 `agy` 运行时及模型（默认 `gemini-4-neon-high`），且**无需数据库表结构迁移**。
5. 完整保留 `pi` 与 `fake` 运行时兼容，切换至 `agy` 后历史 Pi 对话按既有规则冻结为只读可回看。
6. 更新 PM2 部署模板与运维文档，并完成 `gcp-vm` 生产发布、配置切换与端到端实机验收。

### 非目标（Non-Goals）
- 不移除 `pi` 或 `fake` 运行时，不改动历史对话数据。
- 不做数据库 schema 迁移（`v3_settings` 与 `v3_chats` 沿用 `(runtime, provider, model)` 三元组）。
- 不引入常驻 `agy` 进程池（保持每轮一个受守护子进程的清晰生命周期）。

### 反目标（Anti-Goals）
- **禁止**使用 `--dangerously-skip-permissions` 放开终端执行或文件写入权限。
- **禁止**将数据库 URL、API Key 等宿主敏感环境变量透传给 `agy` 子进程，或允许模型读取 `<workdir>/.pi/ia.env`。
- **禁止**在取消/超时/进程崩毁时连带强杀 `agent mcp` 进程树，必须保证在途工具调用写完 `v3_tool_calls` 后优雅退出。

---

## 2. 备选方案与取舍

| 方案 | 说明 | 权衡 | 结论 |
| --- | --- | --- | --- |
| **方案 1：原生 `agy` Runtime** | 在 `internal/agent/runtime` 新增 `agy.go`，复用 `pi-guard` 与 `WriteMCPConfig`，通过 `agy -p --output-format stream-json --settings ...` 驱动，多轮用 `--conversation <id>` 续接 | 零 DB 迁移；保留 `pi`/`fake` 双运行时与只读冻结语义；安全边界与审计语义与 Pi 100% 一致；每轮冷启动约 1–2s | **采用** |
| 方案 2：常驻 `--input-format stream-json` 进程池 | 保持单个 `agy` 进程常驻，多轮喂 stdin NDJSON | 与每轮动态重签 `ia.env`（交易日/`agentSession` 变化）、`agent mcp` 按轮启停及 `pi.lock` 互斥冲突，复杂度高且易残留状态 | 放弃 |
| 方案 3：Shell Wrapper 冒充 `pi` | 写脚本把 `pi` 参数和 JSONL 事件翻译成 `agy` | 无法在设置页与数据库区分运行时；旧 Pi 对话不会按规则冻结；事件翻译脆弱难测 | 放弃 |

---

## 3. 详细设计

### 3.1 运行时配置与环境变量

新增两个可选环境变量（均不触碰 `.env` 密钥）：
- `INVESTMENT_ASSISTANT_AGY_BIN`：`agy` 可执行文件路径，默认 `~/.local/bin/agy`。
- `INVESTMENT_ASSISTANT_AGY_HOME`：`agy` 子进程使用的 `HOME` 目录，默认回退当前进程 `HOME`。
  - 生产环境中 `ia-agent` 自身 `HOME=/var/lib/investment-assistant/home`，而用户 OAuth 登录凭证存放在 `/home/chenjianrui/.gemini/antigravity-cli/`；通过设置 `INVESTMENT_ASSISTANT_AGY_HOME=/home/chenjianrui`，子进程既能直接复用宿主机已授权的 Google OAuth 凭证，又保持 `ia-agent` 自身运行目录隔离。

子进程白名单环境 `buildAgyEnv(extra)`（对齐 `pi.go` 的 `buildEnv`）：
- `HOME=<agyHome>`
- `PATH=<agyHome>/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin`
- 继承所有名称含 `proxy`（不区分大小写）的代理变量
- 追加 `extra`（后写入覆盖同名项）
- 不透传 `INVESTMENT_ASSISTANT_DATABASE_URL`、`FRED_API_KEY`、`SERVER_PWD` 等宿主密钥

### 3.2 MCP 配置与清理（`mcpconfig.go`）

`WriteMCPConfig(workdir, in)` 保持原有返回值签名与 `.pi/ia.env`（`0600`）、`.pi/mcp.json`（`0644`）完全不变，同时额外写入 `<workdir>/.agents/mcp_config.json`（`0644`）：

```json
{
  "mcpServers": {
    "ia": {
      "command": "<agent executable>",
      "args": ["mcp", "--session", "...", "--mode", "chat|brief", "--agent-session", "...", "--env-file", "<abs>/.pi/ia.env"],
      "cwd": "<repo root>"
    }
  }
}
```

- 两种运行时共用同一份 0600 权限的 `<workdir>/.pi/ia.env`；轮次结束时的 `cleanup()` 与启动时的 `SweepEnvFiles()` 均无需改动即可确保密钥文件零残留。
- 若任一文件写入失败，立即清理已写入的 `ia.env` 并返回错误。

### 3.3 `agy` 调用参数与权限边界（`agy.go`）

每次调用经由 `startGuarded`（复用 `pi-guard` 生命线机制与 `live` 进程表、`KillAll()`）启动：

```text
agy -p <prompt> \
  --model <spec.Model> \
  --output-format stream-json \
  --disable-slash-commands \
  --settings <inline-json> \
  [--conversation <saved-id>]
```

注：`-p` 接收紧随其后的单个参数作为 prompt（Go `exec.Command` 按 argv 直传，不经 shell；为防止 prompt 以 `-` 开头被 flag 解析器误判，采用 `--prompt=<prompt>` 形式传参，并在单元测试中覆盖 `-3%` / `--help` 开头输入）。

通过 `--settings` 传入本次会话专属（不落盘）的权限配置（已在 `gcp-vm` 上 `agy 1.5.30` 实测验证）：

```json
{
  "toolPermission": "request-review",
  "enableTerminalSandbox": false,
  "trustedWorkspaces": ["<absWorkdir>"],
  "permissions": {
    "allow": [
      "mcp(ia/*)",
      "read_url(*)",
      "read_file(<agyHome>/.gemini/antigravity-cli/mcp/ia)"
    ],
    "deny": [
      "command(*)",
      "write_file(*)",
      "execute_url(*)",
      "download_url(*)",
      "read_file(<absWorkdir>/.pi/ia.env)"
    ]
  }
}
```

权限语义说明：
- **放行**：`ia` MCP 服务器全部工具（`mcp(ia/*)`）、网页搜索与抓取（`read_url(*)`，以及 `search_web` 内置检索）、读取 `agy` 自动生成的 `ia` MCP schema 描述文件（`<agyHome>/.gemini/antigravity-cli/mcp/ia`）。
- **明确拒绝**（`Deny > Ask > Allow`）：所有终端命令（`command(*)`）、所有文件写入（`write_file(*)`）、浏览器操作与下载（`execute_url(*)`、`download_url(*)`）、读取包含数据库连接的 `ia.env`。
- 工作区外的其他文件读取走默认 `Ask`，在 headless 模式下自动软拒绝。

### 3.4 多轮会话续接

- **每日简报**（`RunInput.SessionID == ""`）：不读取也不写入 `conversation_id`，每次 attempt 均为全新无状态会话，与 Pi `--no-session` 语义一致。
- **用户对话**（`RunInput.SessionID != ""`）：
  - 启动前检查 `<workdir>/.agy/conversation_id`：若存在非空内容，则追加 `--conversation <id>` 续接上下文。
  - 运行期间收到 `init` 或 `result` 事件中的非空 `conversation_id` 时，原子写入 `<workdir>/.agy/conversation_id`（`0600`）。
  - 无需新增数据库列，不同 `chat_id` 天然按 `<base>/chats/<chat_id>/` 隔离。

### 3.5 `stream-json` 事件映射

基于 `gcp-vm` 实测的 `agy 1.5.30` NDJSON 输出格式，映射规则如下：

| `agy` NDJSON 事件 | 匹配条件 | 映射为 `runtime.Event` |
| --- | --- | --- |
| `init` | `conversation_id != ""` | 持久化 `conversation_id`（不发外部事件） |
| `step_update` (`agent_response`) | `text_delta != ""` | `Event{Kind: "text", Text: text_delta}` |
| `step_update` (`agent_response`, `DONE`) | `usage != nil` | `Event{Kind: "usage", Usage: {input, output, total}}` 并累加至本轮 `total` |
| `step_update` (`tool`, `ACTIVE`) | `ia` MCP 工具（`call_mcp_tool` 且 `ServerName=="ia"`，或 `mcp__ia__*`） | `Event{Kind: "tool_start", Tool: <toolName>}` |
| `step_update` (`tool`, `DONE` 或 `ERROR`) | 同上 `ia` MCP 工具 | `Event{Kind: "tool_end", Tool: <toolName>, Ref: <从 tool_info.output 解析的 call:N>}` |
| `step_update` (`tool`, `read_file` 等非 `ia` 工具) | 内部 schema 读取或联网搜索 | `search_web`/`read_url_content` 可选映射为 `tool_start`/`tool_end`（无 `Ref`）；`read_file` 读取 MCP schema 目录静默忽略，避免前端展示内部噪音 |
| `result` | `status == "SUCCESS"` | `Event{Kind: "done", Usage: total}` |
| `result` | `status == "CANCELED"` 或 `"INTERRUPTED"` | `Event{Kind: "cancelled"}` |
| `result` | 其他状态 | `Event{Kind: "error", Text: result.error \|\| "error"}` |
| 流提前 EOF（无 `result`） | 进程退出且未收到 `result` | `Event{Kind: "error", Text: "agy_ended_without_result"}` |

补充细节：
- 超时与取消处理复用 `pi.go` 的 `pollInterval` / `reapWait` / `process.reap()` 模式；`pi.go` 中的 `process` 与 `start()` 抽离为包内共享辅助，避免重复代码。
- 若 `step_update` 未推送任何 `text_delta` 但 `result.response` 非空（防御极端合并输出），在发出 `done` 前补发一次 `Event{Kind: "text", Text: result.response}`；正常流式输出已收到 `text_delta` 时不重复发送。

### 3.6 设置选项、校验、调度器与 CLI

1. **`runtime/settings.go`**：
   - `Names = []string{"pi", "agy", "fake"}`，定义 `AgyProvider = "antigravity"`。
   - `Options(piDir)`：
     - 保留原有 Pi 目录下 `models.json` / `auth.json` 读取。
     - 当 `AgyBinary()` 可执行时，将 `"antigravity"` 加入 `Providers`，并以短超时（5 秒）调用 `agy models` 解析第一列模型 slug 填入 `Models["antigravity"]`（执行失败时降级为空切片，不阻塞设置页加载）。
   - `Check(ctx, spec, piDir)`：
     - `spec.Runtime == "agy"` 时：校验 `spec.Provider == "antigravity"`；运行 `agy login --status`（使用 `buildAgyEnv(nil)`，确保检查 `INVESTMENT_ASSISTANT_AGY_HOME` 对应凭证），无法启动或非 0 退出时返回明确中文错误提示。
   - `Build(spec, caller)`：增加 `case "agy": return NewAgy(""), nil`。
2. **`internal/scheduler/handler/daily.go`**：更新白名单校验为支持 `pi`、`agy`、`fake`（遵循 `archtest` 服务隔离约束，不跨服务 import `internal/agent/runtime`）。
3. **`cmd/ia/daily.go`**：`--runtime` 校验已引用 `runtime.Names`，同步更新 usage 与错误文案为动态生成（`{pi,agy,fake}`）。
4. **前端 `frontend/src/features/settings/SettingsView.tsx`**：
   - 保持现有表单结构与“直接输入”开关不变；
   - 按所选 `runtime` 过滤 `provider` 下拉列表：`runtime === "agy"` 时仅提供 `antigravity`（切到 `agy` 时自动选中 `antigravity` 并清空不兼容旧模型），`runtime === "pi"` 时排除 `antigravity`，`fake` 不限制。

### 3.7 生产部署与文档

- 更新 `deploy/pm2/ecosystem.config.cjs`（以及 `gcp-vm:/opt/investment-assistant-go/ecosystem.config.cjs`）：为 `ia-agent` 增加 `INVESTMENT_ASSISTANT_AGY_BIN`（`/home/chenjianrui/.local/bin/agy`）与 `INVESTMENT_ASSISTANT_AGY_HOME`（`/home/chenjianrui`）。
- 同步更新 `docs/operations/go-agent.md`、`docs/operations/go-daily.md`、`deploy/pm2/README.md` 与 `docs/getting-started.md` 中关于 `agy` 运行时、环境变量与权限边界的说明。
- 合并 `main` 后按 `push-ia-prod` 流程交叉编译、同步产物、`pm2 startOrReload`，通过 `ia daily settings set --runtime agy --provider antigravity --model gemini-4-neon-high` 切换生产配置，并做真实对话 + MCP 工具调用端到端验收。

---

## 4. 验证计划

1. **单元测试**：
   - `backend/internal/agent/runtime/agy_test.go`：用假 `agy` 脚本覆盖 `stream-json` 正常流式、MCP `call_mcp_tool`（`call:N` 提取、工具错误 `ERROR` 状态、忽略内部 `read_file`）、`--settings` 权限 JSON 校验、白名单环境变量、`--prompt=-3%` 前缀安全、多轮 `conversation_id` 读写与简报无状态、取消/超时/无 `result` 异常退出、`KillAll` 与不杀子进程树（`agent mcp` 存活）。
   - `mcpconfig_test.go`：验证同时生成 `.pi/mcp.json` 与 `.agents/mcp_config.json`，且共用同一 `ia.env`。
   - `settings_test.go`：验证 `agy` 的 `Options`（`agy models` 解析与降级）、`Check`（`agy login --status` 成功/未登录/不可执行）、`Build`。
   - `scheduler/handler/daily_test.go`、`cmd/ia/daily_test.go`：验证 `agy` 参数白名单。
   - `frontend/src/features/settings/SettingsSheet.test.tsx`：验证 `runtime` 与 `provider`/`model` 联动过滤。
2. **全量验证**（收尾前）：`go vet ./...`、`go test ./...`（带一次性库）、`go test -tags fakescript ./...`、`cd frontend && npm test && npm run build`。
3. **生产实机验收**：`push-ia-prod` 健康检查 + 切换生产设置为 `agy / antigravity / gemini-4-neon-high` + 实测一条生产对话调用 `ia` 工具并返回正常结果与审计记录。
