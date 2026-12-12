# `agy`（Antigravity CLI）运行时接入实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 `investment-assistant` 中原生接入 `agy`（Antigravity CLI）作为与 `pi`、`fake` 并列的 Agent 运行时，保持零数据库迁移、严格的工具权限隔离与完整的 `agent mcp` 审计语义，并完成合并、生产发布与切换至 `gemini-4-neon-high`。

**Architecture:** 在 `backend/internal/agent/runtime/` 抽离 `pi-guard` 进程流辅助供 `pi.go` 与新建的 `agy.go` 共用；`WriteMCPConfig` 同步写出 `.pi/mcp.json` 与 `.agents/mcp_config.json`（共用 `0600` 的 `.pi/ia.env`）；`agy.go` 通过 `agy --prompt=<text> --model <model> --output-format stream-json --disable-slash-commands --settings <json>` 驱动无头运行，将 `stream-json` 映射为统一 `runtime.Event`，并用 `<workdir>/.agy/conversation_id` 续接多轮对话。`settings`、`scheduler`、`ia CLI` 与前端设置表单同步开放 `agy` 选项与联动校验。

**Tech Stack:** Go 1.24 (Gin, GORM, Cobra), React 19 + TypeScript + Vitest, Antigravity CLI (`agy` 1.5.30), PM2 (`gcp-vm`).

**Spec:** [docs/specs/2026-12-12-agy-runtime-design.md](../specs/2026-12-12-agy-runtime-design.md)

## Global Constraints

- **Worktree 隔离**：所有改动在 `.worktrees/2026-12-12-接入agy运行时`（分支 `feature/2026-12-12-接入agy运行时`）完成，禁止直接在 `main` 开发。
- **零数据库迁移**：沿用 `v3_settings` / `v3_chats` 三元组 `(runtime, provider, model)`，`agy` 规范提供方固定为 `antigravity`，多轮 `conversation_id` 仅存于 `<workdir>/.agy/conversation_id`。
- **服务隔离（`archtest`）**：`internal/scheduler/handler` 禁止 import `internal/agent/runtime`；保持既有分层与隔离规则零违规。
- **权限与密钥边界**：`agy` 禁止使用 `--dangerously-skip-permissions`；`--settings` 必须使用 `toolPermission: "request-review"`、`enableTerminalSandbox: false`，`allow` 仅放行 `mcp(ia/*)`、`read_url(*)` 与 `<agyHome>/.gemini/antigravity-cli/mcp/ia`，`deny` 必须封锁 `command(*)`、`write_file(*)`、`execute_url(*)`、`download_url(*)` 与 `<absWorkdir>/.pi/ia.env`；子进程环境走白名单，不透传数据库 URL 与 API Key。
- **进程守护**：`agy` 必须经 `startGuarded`（`pi-guard` 生命线）启动并登记至 `live` 表，取消/超时/退出只杀 `agy`，不杀进程组，保障 `agent mcp` 写完审计行后退出。
- **测试分级**：每个 Task 仅跑本 Task 相关单测；全量门禁（`go vet ./...`、`go test ./...`、`go test -tags fakescript ./...`、`cd frontend && npm test && npm run build`）仅在 Task 4 统一跑一次。
- **审查一轮**：每个实现 Task 完成后派一轮独立审查并修复，全量 code review 在 Task 4 做一次。

## Review Focus

以下 5 类边界输入/失败模式最容易在线上踩坑，已全部绑定到对应 Task 的测试用例：
1. **Prompt 以 `-` 开头**（如 `-3% 止损怎么看` 或 `--help`）：`agy` 必须使用 `--prompt=<prompt>`，防止参数解析器把用户提问当 flag 报错（Task 1 `TestAgyArgvEnvAndSettings`）。
2. **`ia` MCP 工具调用失败返回 `state: "ERROR"`**：必须仍发出 `tool_end` 事件，避免前端 SSE 永久悬挂在工具运行态（Task 1 `TestAgyStreamMapping`）。
3. **无流式 `text_delta` 仅 `result.response` 非空 / 流中途崩溃无 `result`**：前者补发 `text` 后发 `done`；后者必须发 `error("agy_ended_without_result")`，绝不静默当成 `done`（Task 1 `TestAgyStreamMapping`）。
4. **开发机或 CI 已安装全局 `~/.local/bin/agy` 导致旧测试污染**：`Options()` / `Check()` 严格尊重 `INVESTMENT_ASSISTANT_AGY_BIN` 与 `INVESTMENT_ASSISTANT_AGY_HOME`，旧 Pi/contract 测试显式隔离该变量，确保任意宿主机结果稳定（Task 1 `TestSettingsOptionsAndCheck`、Task 2）。
5. **前端设置页切换运行时残留不兼容 `provider`/`model`**：从 `pi / xai / grok-4.7` 切到 `agy` 时自动切到 `antigravity` 并清空旧模型；切回 `pi` 时过滤掉 `antigravity`（Task 3 `SettingsSheet.test.tsx`）。

## 执行顺序与依赖

```text
Task 1（后端 Runtime 与 MCP 核心层）
  ├──▶ Task 2（后端编排、CLI、契约夹具适配）  ──┐（文件完全不重叠，可并行）
  └──▶ Task 3（前端 SettingsView 联动与测试）  ──┘
                                                 ▼
Task 4（部署配置、运维文档、全量门禁、合并与生产发布验收）
```

- **Task 1** 先行，确立 `runtime.Names`、`runtime.AgyProvider`、`NewAgy`、`WriteMCPConfig` 与 `Options`/`Check`/`Build` 契约。
- **Task 2** 与 **Task 3** 文件零重叠（Go `scheduler`/`cmd/ia`/`testdata` vs `frontend/src/features/settings/`），在 Task 1 完成后可并行执行。
- **Task 4** 汇总 PM2 模板与运维文档更新、跑全量验证与总审查、合并回 `main`、执行 `push-ia-prod` 并完成生产实机切换与验收。

---

### Task 1: 后端 Runtime 核心层（`agy.go`、共享进程流、`mcpconfig.go`、`settings.go`）

**Files:**
- Create: `backend/internal/agent/runtime/agy.go`
- Create: `backend/internal/agent/runtime/agy_test.go`
- Create: `backend/internal/agent/runtime/testdata/fakeagy/main.go`
- Modify: `backend/internal/agent/runtime/pi.go`（抽离共享 `runLoop`/复用已有 `process`、`start`、`live`、`KillAll`、`expandUser`、`envOr`）
- Modify: `backend/internal/agent/runtime/mcpconfig.go`（同时写 `.agents/mcp_config.json`）
- Modify: `backend/internal/agent/runtime/mcpconfig_test.go`
- Modify: `backend/internal/agent/runtime/settings.go`（`Names`、`AgyProvider`、`AgyBinary`、`AgyHome`、`Options`、`Check`、`Build`）
- Modify: `backend/internal/agent/runtime/settings_test.go`
- Modify: `backend/internal/agent/runtime/helpers_test.go`（新增 `fakeAgy(t)` 辅助）

**Interfaces:**
- Produces:
  - `runtime.Names = []string{"pi", "agy", "fake"}`
  - `runtime.AgyProvider = "antigravity"`
  - `runtime.AgyBinary() string`（`INVESTMENT_ASSISTANT_AGY_BIN`，默认 `~/.local/bin/agy`）
  - `runtime.AgyHome() string`（`INVESTMENT_ASSISTANT_AGY_HOME`，默认 `os.Getenv("HOME")`）
  - `runtime.NewAgy(binary string) Runtime`
  - `runtime.WriteMCPConfig(workdir string, in MCPInput) (path string, cleanup func(), err error)`（除原有 `.pi/ia.env` 与 `.pi/mcp.json` 外，额外原子写出 `<workdir>/.agents/mcp_config.json`）
  - `runtime.Options(piDir string) Choices`（若 `AgyBinary()` 可执行则追加 `"antigravity"` 及 `agy models` 解析出的模型列表；失败降级为空列表）
  - `runtime.Check(ctx context.Context, spec Spec, piDir string) []string`（对 `agy` 校验 `spec.Provider == "antigravity"` 并以 `buildAgyEnv(nil)` 执行 `agy login --status`）

- [ ] **Step 1: 编写假 `agy` 测试替身与失败单测**
  - 新建 `backend/internal/agent/runtime/testdata/fakeagy/main.go`：读取同目录或环境配置 `FAKE_AGY_CONFIG` JSON，支持：
    - 记录 `argv`、`env`、`cwd`、`pid`、`grandchild`（可选起长期存活子进程用于验证不杀进程树）
    - 处理 `login --status`（返回配置的退出码与 stderr）
    - 处理 `models`（输出制表符分隔的 `slug\tLabel` 行或配置的退出码）
    - 处理 `-p` / `--prompt=...`（逐行重放 NDJSON 流、支持每行延迟或阻塞等待信号，用于测取消/超时）
  - 在 `helpers_test.go` 增加 `fakeAgy(t)`（参考 `fakePi(t)` 单次编译缓存）。
  - 新建 `backend/internal/agent/runtime/agy_test.go`，编写失败测试覆盖：
    - `TestAgyStreamMapping`：覆盖 `init`、`agent_response` 增量 `text_delta` + `usage`、`call_mcp_tool`（`ia` 工具 `ACTIVE`→`tool_start`、`DONE`→`tool_end` + `call:N` 提取、`ERROR`→`tool_end`）、忽略 `read_file` MCP schema、`search_web` 映射、`result` (`SUCCESS`/`CANCELED`/`INTERRUPTED`/`ERROR`)、仅 `result.response` 无 `text_delta` 补发、流提前 EOF 报 `agy_ended_without_result`。
    - `TestAgyArgvEnvAndSettings`：验证 `--prompt=-3% 跌幅`、`--model`、`--output-format stream-json`、`--disable-slash-commands`、`--settings` JSON 中的 `toolPermission: "request-review"`、`enableTerminalSandbox: false`、`trustedWorkspaces`、`permissions.allow`（含 `mcp(ia/*)`、`read_url(*)`、`read_file(<agyHome>/.gemini/antigravity-cli/mcp/ia)`）与 `permissions.deny`（含 `command(*)`、`write_file(*)`、`execute_url(*)`、`download_url(*)`、`read_file(<absWorkdir>/.pi/ia.env)`）；验证白名单环境不含 `INVESTMENT_ASSISTANT_DATABASE_URL`/`FRED_API_KEY`、保留代理变量与 `INVESTMENT_ASSISTANT_AGY_HOME`。
    - `TestAgyConversationPersistence`：验证 `SessionID != ""` 首轮不传 `--conversation` 并将 `conversation_id` 写入 `<workdir>/.agy/conversation_id`（`0600`），次轮传入 `--conversation <id>`；验证 `SessionID == ""`（简报）不读不写 `conversation_id`。
    - `TestAgyCancelTimeoutAndKillAll`：验证 ctx 取消发 `cancelled`、超时发 `error("timeout")`、`KillAll()` 只杀 `agy` 不杀孙进程。
  - 更新 `mcpconfig_test.go`：验证 `.agents/mcp_config.json` 与 `.pi/mcp.json` 同指 `ia` 且共用 `.pi/ia.env`；验证写失败时清理 `ia.env`。
  - 更新 `settings_test.go`：显式设置 `INVESTMENT_ASSISTANT_AGY_BIN`（默认指向不存在路径保既有断言稳定），补充 `agy` 的 `Options`（`agy models` 正常与失败降级）、`Check`（错误 provider、`login --status` 0/非 0/二进制缺失）与 `Build`。

- [ ] **Step 2: 运行定向单测确认失败（TDD 红灯）**
  - Run: `cd backend && go test ./internal/agent/runtime/...`
  - Expected: 编译/断言 FAIL（`NewAgy` / `AgyProvider` 未定义）。

- [ ] **Step 3: 实现 `mcpconfig.go`、`settings.go` 与 `agy.go`**
  - `mcpconfig.go`：在写出 `.pi/mcp.json` 后创建 `<workdir>/.agents` 并原子写出 `<workdir>/.agents/mcp_config.json`（含 `mcpServers.ia`: `command`, `args`, `cwd`）；失败时调用 `remove()` 清理 `ia.env`。
  - `settings.go`：
    - `Names = []string{"pi", "agy", "fake"}`，`const AgyProvider = "antigravity"`。
    - `AgyBinary()` 与 `AgyHome()`。
    - `Options(piDir)`：保留 Pi 逻辑；检查 `AgyBinary()` 可执行时加入 `AgyProvider` 并调用 `agyModels(binary)`（5s 超时，解析每行 `strings.Fields` 或 `\t` 首列，跳过 `Fetching...` 进度行，去重保序）。
    - `Check(ctx, spec, piDir)`：为 `agy` 校验 provider 与 `agy login --status`（使用 `buildAgyEnv(nil)`）。
    - `Build(spec, caller)`：新增 `case "agy": return NewAgy(""), nil`。
  - `agy.go`：
    - 实现 `agy` 结构体与 `NewAgy(binary string) Runtime`、`Name() string` (`"agy"`)、`Run(ctx, in, out) error`。
    - 复用 `pi.go` 的 `start`、`process`、`live`、`KillAll`、`pollInterval`、`reapWait`。
    - 实现 `buildAgyEnv`、`agySettingsJSON`、`readConversationID`/`writeConversationID`、`parseAgyLine`、`refFromJSONText`。

- [ ] **Step 4: 运行定向单测验证绿灯**
  - Run: `cd backend && go test -v ./internal/agent/runtime/...`
  - Expected: 全部 PASS。

- [ ] **Step 5: 提交 Task 1**
  - `git add backend/internal/agent/runtime/`
  - `git commit -m "feat(agent): add agy runtime, mcp_config output, and settings checks"`

---

### Task 2: 后端编排、Scheduler、CLI 与契约测试适配（可与 Task 3 并行）

**Files:**
- Modify: `backend/internal/scheduler/handler/daily.go`
- Modify: `backend/internal/scheduler/handler/daily_test.go`
- Modify: `backend/cmd/ia/daily.go`
- Modify: `backend/cmd/ia/daily_test.go`
- Modify: `backend/internal/agent/handler/helpers_test.go`
- Modify: `backend/internal/agent/handler/settings_write_test.go`
- Modify: `backend/cmd/agent/contract_test.go`（如需隔离 `INVESTMENT_ASSISTANT_AGY_BIN`）
- Modify: `backend/testdata/http/GET_settings_options.json`
- Modify: `backend/testdata/http/PUT_settings__unknown_runtime.json`
- Modify: `backend/testdata/cli/daily/settings_options.txt`
- Modify: `backend/testdata/cli/daily/settings_set_unknown_runtime.txt`
- Modify: `backend/testdata/cli/daily/settings_set_missing_arguments.txt`
- Modify: `backend/testdata/cli/daily/run_unknown_runtime.txt`

**Interfaces:**
- Consumes: Task 1 的 `runtime.Names`、`runtime.AgyProvider`、`runtime.AgyBinary()`、`runtime.Check`。
- Produces:
  - `POST /internal/daily/run` 接受 `spec.runtime` 为 `pi`、`agy` 或 `fake`。
  - `ia daily run --runtime agy` 与 `ia daily settings set --runtime agy --provider antigravity --model <slug>` 完整可用。

- [ ] **Step 1: 更新并补充失败测试**
  - `backend/internal/scheduler/handler/daily_test.go`：增加 `{"collect": false, "spec": {"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}}` 成功断言。
  - `backend/internal/agent/handler/settings_write_test.go`：更新未知运行时断言为 `"未知运行时：x（可选 pi、agy、fake）"`，并补充 `agy` 设置保存成功与未登录失败用例；在 `handler/helpers_test.go` 中默认隔离 `INVESTMENT_ASSISTANT_AGY_BIN` 为不存在路径以免宿主机 `agy` 污染既有测试。
  - `backend/cmd/ia/daily_test.go`：在 `TestDailySettings` 中隔离 `INVESTMENT_ASSISTANT_AGY_BIN`，并补充 `ia daily settings set --runtime agy ...` 测试；检查 `cmd/agent/contract_test.go` 同样隔离 `INVESTMENT_ASSISTANT_AGY_BIN`。
  - 同步更新上述 6 个 golden 夹具中的 `runtimes` / `可选 pi、agy、fake` / `{pi,agy,fake}`。

- [ ] **Step 2: 运行相关包测试确认失败**
  - Run: `cd backend && go test ./internal/scheduler/handler/... ./internal/agent/handler/... ./cmd/ia/... ./cmd/agent/...`
  - Expected: `scheduler/handler` 与 `cmd/ia` 因旧白名单/文案 FAIL。

- [ ] **Step 3: 实现 `scheduler/handler/daily.go` 与 `cmd/ia/daily.go` 适配**
  - `backend/internal/scheduler/handler/daily.go`：将 `spec.Runtime` 白名单改为 `slices.Contains([]string{"pi", "agy", "fake"}, spec.Runtime)`，错误文案改为 `"spec 需要 runtime（pi、agy 或 fake）、provider、model 全部给出"`（不跨服务 import `internal/agent/runtime`）。
  - `backend/cmd/ia/daily.go`：将 `badRuntime`、usage 字符串和 `--runtime` 选项列表动态基于 `runtime.Names` 生成（`{pi,agy,fake}` / `'pi', 'agy', 'fake'`）。

- [ ] **Step 4: 运行相关包测试验证绿灯**
  - Run: `cd backend && go test ./internal/scheduler/handler/... ./internal/agent/handler/... ./cmd/ia/... ./cmd/agent/... ./internal/archtest/...`
  - Expected: 全部 PASS（包括 `archtest`）。

- [ ] **Step 5: 提交 Task 2**
  - `git add backend/internal/scheduler/handler/ backend/cmd/ia/ backend/cmd/agent/ backend/internal/agent/handler/ backend/testdata/`
  - `git commit -m "feat(agent,scheduler,cli): accept agy runtime across settings, scheduler, and ia cli"`

---

### Task 3: 前端设置页联动与测试（可与 Task 2 并行）

**Files:**
- Modify: `frontend/src/features/settings/SettingsView.tsx`
- Modify: `frontend/src/features/settings/SettingsSheet.test.tsx`

**Interfaces:**
- Consumes: `GET /api/settings/options` 返回的 `SettingsOptions { runtimes: string[]; providers: string[]; models: Record<string, string[]> }`（`agy` 对应 provider 为 `"antigravity"`）。
- Produces: `SettingsView` 表单按 `runtime` 联动过滤 `provider` 与 `model` 选项。

- [ ] **Step 1: 在 `SettingsSheet.test.tsx` 添加失败测试**
  - 测试在 `options` 含 `runtimes: ['pi', 'agy', 'fake']`、`providers: ['antigravity', 'example']`、`models: { antigravity: ['gemini-4-neon-high'], example: ['example-model'] }` 时：
    - 切到 `agy` 后自动将 `provider` 切为 `antigravity`、清空不兼容旧 `model`，下拉模型列表显示 `gemini-4-neon-high`；
    - 切回 `pi` 后 `provider` 下拉排除 `antigravity`；
    - 提交 `PUT /api/settings` 携带 `{"runtime":"agy","provider":"antigravity","model":"gemini-4-neon-high"}`。

- [ ] **Step 2: 运行前端单测确认失败**
  - Run: `cd frontend && npx vitest run src/features/settings/SettingsSheet.test.tsx`
  - Expected: 新增用例 FAIL。

- [ ] **Step 3: 更新 `frontend/src/features/settings/SettingsView.tsx`**
  - 增加 `AGY_PROVIDER = 'antigravity'` 与 `providersFor(runtime, providers)`：
    - `runtime === 'agy'` → 若 `providers` 含 `antigravity` 则返回 `['antigravity']`，否则返回 `[]`（自动回退文本输入，也可保留“直接输入”）；
    - `runtime === 'pi'` → 过滤掉 `antigravity`；
    - 其他（如 `fake`）→ 返回全部 `providers`。
  - 在 `pick('runtime', value)` 时：若 `value === 'agy'` 则自动将 `provider` 置为 `antigravity`（若旧 `model` 不在 `options.models['antigravity']` 中则清空 `model`）；若切到 `pi` 且原 `provider === 'antigravity'` 则清空 `provider` 和 `model`。

- [ ] **Step 4: 运行前端单测验证绿灯**
  - Run: `cd frontend && npx vitest run src/features/settings/SettingsSheet.test.tsx`
  - Expected: 全部 PASS。

- [ ] **Step 5: 提交 Task 3**
  - `git add frontend/src/features/settings/`
  - `git commit -m "feat(frontend): link provider and model options for agy runtime in settings"`

---

### Task 4: 部署模板、运维文档、全量验收、合并与生产发布切换

**Files:**
- Modify: `deploy/pm2/ecosystem.config.cjs`
- Modify: `deploy/pm2/README.md`
- Modify: `docs/operations/go-agent.md`
- Modify: `docs/operations/go-daily.md`
- Modify: `docs/getting-started.md`

- [ ] **Step 1: 更新部署模板与运维文档**
  - `deploy/pm2/ecosystem.config.cjs`：在 `ia-agent` 的 `env` 中增加 `INVESTMENT_ASSISTANT_AGY_BIN`（`process.env.IA_AGY_BIN || "/home/chenjianrui/.local/bin/agy"` 或按宿主配置注释说明）与 `INVESTMENT_ASSISTANT_AGY_HOME`（`process.env.IA_AGY_HOME || ""`，生产配置为 `/home/chenjianrui`）。
  - 同步更新 `docs/operations/go-agent.md`、`docs/operations/go-daily.md`、`deploy/pm2/README.md`、`docs/getting-started.md`，写清 `agy` 运行时、两个新环境变量、`.agents/mcp_config.json`、权限边界（允许 `ia` MCP + 联网搜索，禁用命令与文件写）与 `agy login --no-browser` 操作方式。
  - 提交文档与模板改动。

- [ ] **Step 2: 跑齐所有全量验证门禁**
  - `cd backend && go vet ./...`
  - `cd backend && go test ./...`（带本地测试库环境，若需一次性库按仓库测试约定）
  - `cd backend && go test -tags fakescript ./...`
  - `cd frontend && npm test && npm run build`
  - 检查 `backend/scripts/docslinks_test.go`（包含在 `go test ./...` 中）通过，确保无断链。

- [ ] **Step 3: 全量 Code Review**
  - 对整个特性分支 `main..HEAD` 做一轮完整 diff 审查，确认无遗漏、无密钥泄露、无架构违例，如有问题修复并复测。

- [ ] **Step 4: 合并回 `main` 并清理 worktree 与分支**
  - 切回主仓库 `main`，`git merge --no-ff feature/2026-12-12-接入agy运行时`（或快进合并，保持清晰历史）。
  - 删除 `.worktrees/2026-12-12-接入agy运行时` 与已合并分支 `feature/2026-12-12-接入agy运行时`。

- [ ] **Step 5: 按 `push-ia-prod` 发布至 `gcp-vm` 并切换生产配置**
  - 检查远端 `pi.lock` 空闲。
  - 本地交叉编译 Linux amd64 静态二进制（不含 `-tags fakescript`）与前端 `dist` 并 `rsync` 至 `gcp-vm:/opt/investment-assistant-go`。
  - 在 `gcp-vm:/opt/investment-assistant-go/ecosystem.config.cjs` 为 `ia-agent` 补齐 `INVESTMENT_ASSISTANT_AGY_BIN: "/home/chenjianrui/.local/bin/agy"` 与 `INVESTMENT_ASSISTANT_AGY_HOME: "/home/chenjianrui"`，执行 `pm2 startOrReload /opt/investment-assistant-go/ecosystem.config.cjs --update-env && pm2 save`。
  - 执行全链路健康检查（5 个服务 `/internal/healthz`、4 个 DB 指纹、监听端口、公网 HTTPS API）。
  - 切换生产设置：`ia daily settings set --runtime agy --provider antigravity --model gemini-4-neon-high`，并用 `ia daily settings show` 与 `GET /api/settings/options` 核验。
  - 发起一次生产真实对话验收（通过已鉴权 HTTPS API 创建测试对话并提问触发 `ia` 工具调用），确认正常流式返回、写入 `v3_tool_calls` 审计记录，且不报错；清理本地 `.local/prod-bundle`。
