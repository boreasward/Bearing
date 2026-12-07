# PRD：Go + React 迁移第 1+2 期（只读页面、写操作与账户）

> 范围来源：`input.md`、spec `docs/specs/2026-12-05-go-react-migration-design.md` §7、§11、§12。本文只写"要什么、怎么判定做到了"，不写实现方案；实现分层、包结构、事务写法由架构师决定。

## 1. 目标

1. 把投资助手的 15 个页面读接口和 7 个写接口从 Python 移植到 Go 的两个领域服务：`portfolio`（`127.0.0.1:8793`）与 `research`（`127.0.0.1:8792`）。请求参数、状态码、JSON 结构与值都与 Python 一致，写接口的事务边界、错误码、错误体也与 Python 一致。
2. 用 React（shadcn/ui，沿用第 0 期的令牌与设计守护）做出 `web/` 里的全部页面，包括写操作的对话框、确认、错误提示与写后刷新。经 `gateway`（8790）打开，页面上显示的数字与文字与 Svelte 版一致。
3. `gateway` 路由表把已移植的路由转给对应 Go 服务，`/api/briefs*`、`/api/chats*`、`/api/settings*` 与其余未移植路由照旧转 Python。
4. 先修掉第 0 期全量审查遗留的 4 条问题，每条带测试。
5. 用金样、接口快照、写操作对照、页面对照四种手段证明"和 Python 一样"。线上 Python 系统与真实库全程不动。

```mermaid
flowchart LR
  B[浏览器] --> GW[gateway :8790]
  GW -->|已移植 GET 与写接口| PF[portfolio :8793]
  GW -->|已移植 GET| RS[research :8792]
  GW -->|briefs / chats / settings 与其余| PY[Python :8787 或临时页面服务]
  PF --> DB[(一次性库)]
  RS --> DB
  PY --> DB
```

## 2. 非目标

- 不移植 `/api/briefs*`、`/api/chats*`、`/api/settings*`（含 `PUT /api/settings`），它们归 `agent`，第 4 期做；本期只让前端按接口契约做出对话历史（只读）与设置（只读 + 设置面板），请求经网关到 Python。
- 不做对话面板（发消息、流式、取消）、不做 MCP 工具面、不做 Pi 子进程。
- 不做采集、指标、信号、体检、事实任务、回测计算：这些是第 3 期，由另一个运行并行做。本运行不碰对方的目录（见 AC-60）。
- 不改任何 Python 业务代码、`web/` 源码、`migrations/`；不加 gorm AutoMigrate。
- 不碰线上服务（8787）、LaunchAgent / systemd 定时任务、真实数据库；不重启任何线上进程。
- 不做用户在 8790 上的"真实操作"验收（留给合并后用户自己做，spec §12.3）。
- 不做 LaunchAgent、systemd、Docker compose 的改动（第 5 期）。
- 不做 `scheduler`、`agent` 服务，不做 `/api/runs` 之外的新接口，不新增接口字段。

## 3. 用户故事

**第 0 期遗留**

- US-1：作为维护者，我想先修掉第 0 期审查遗留的四条问题，以便新增多个服务和路由去向时不踩已知的坑。

**第 1 期：只读**

- US-2：作为投资者，我想经网关访问 `portfolio` 的计划、账户、账本、复盘等读接口并拿到与 Python 完全一致的数据，以便页面显示的数字不会因为迁移而变。
- US-3：作为投资者，我想经网关访问 `research` 的关注、信号统计、市场、回测、任务记录读接口并拿到与 Python 完全一致的数据，以便同上。
- US-4：作为维护者，我想让网关路由表只把已移植的路由指向 Go 服务、其余仍转 Python，以便新旧并存、随时可停在这一期。
- US-5：作为维护者，我想补齐带参数与未覆盖路由的接口快照，并让 Go handler 测试对同一份种子数据断言等价，以便"一致"有机器可判定的标准。
- US-6：作为投资者，我想在 React 里看到壳与导航、今日、计划（列表与详情）、关注（列表与个股）、账户（只读部分）、市场、复盘、回测、任务、对话历史（只读）、设置（只读）与组件画廊，以便不用 Svelte 页面也能看全部信息。

**第 2 期：写操作与账户**

- US-7：作为投资者，我想在 React 里记成交、记出入金、做对账、作废记录，以便账户数据在新页面上也能维护。
- US-8：作为投资者，我想在 React 里确认止损单、上移止损、取消计划，以便计划线的操作在新页面上也能完成。
- US-9：作为投资者，我想在 React 里打开设置面板并按接口契约提交设置，以便设置的交互与 Svelte 版一致（提交仍落到 Python）。
- US-10：作为维护者，我想让执行侧纯函数有金样、写接口有 Python/Go 双跑对照，以便确认 Go 版写出来的表内容与 Python 一致。

**收尾**

- US-11：作为维护者，我想一个脚本起全部已有服务，并有页面对照与文档更新，以便合并后别人能照文档跑起来、并看到两边页面一致的证据。
- US-12：作为维护者，我想本运行严守硬约束（不碰真实库与 Python、不越过文件归属、架构守护与全量测试通过），以便合并时不出事故。

## 4. 验收标准

> 通用判定方式：凡写"与 Python 一致"，均指对同一份种子数据，Go 的响应与 `contracts/http/` 快照（或写操作对照里 Python 的实际输出）在键集合、值类型、值内容上等价；易变字段（时间戳等）按第 0 期导出脚本的抹平规则处理。

### 4.1 第 0 期审查遗留（US-1）

- **AC-1**：`config.Load` 解析 `.env` 时不展开 `$VAR`：`B=p$W0RD#x` 读成字面 `p$W0RD#x`，`C="q$HOME"` 读成字面 `q$HOME`。有单元测试覆盖带 `$大写字母` 与 `#` 的值，且测试在改动前失败、改动后通过。
- **AC-2**：文档（`backend/README.md` 或配置相关文档）写明：Python 的鉴权变量在 `load_dotenv` 之前就读取、并不从 `.env` 取，Go 版与此的差异与取值来源。
- **AC-3**：在一个不在仓库目录内的工作目录启动、且只给了 `IA_MIGRATIONS_DIR` 与 `IA_STATIC_DIR` 时，`config.Load` 成功不报错；只有在需要仓库根来推默认值（相应变量未给出）时才查找仓库根，找不到才报错。有测试覆盖这两种情形。
- **AC-4**：路由表里出现在 `proxies` 中没有登记的去向时，`gateway.New` 返回错误（启动失败），不会 nil panic；测试覆盖"缺一个去向"的情形，错误信息包含缺失的去向名。
- **AC-5**：客户端在上游响应头之前断开（`context.Canceled`）时，网关不写 502、不记 `upstream unavailable`；其他上游不可达仍返回原有 502 与错误体。有测试覆盖两种情形。

### 4.2 服务与网关（US-2、US-3、US-4）

- **AC-6**：`cmd/portfolio` 与 `cmd/research` 各自可编译为独立可执行文件，默认分别监听 `127.0.0.1:8793` 与 `127.0.0.1:8792`，地址可由 `IA_PORTFOLIO_ADDR`、`IA_RESEARCH_ADDR` 覆盖；各自提供 `/internal/healthz`（与 `marketdata` 同一约定），只监听回环地址、不做鉴权。
- **AC-7**：`internal/clients/portfolio` 与 `internal/clients/research` 各自给出接口类型与 Go 客户端；有测试对一个起在测试服务器上的服务调用客户端并断言结果。
- **AC-8**：`portfolio` 与 `research` 服务之间、以及它们与 `marketdata`、`gateway` 之间不互相导入 `internal/<服务>`，只经 `internal/clients/*` 通信；`archtest` 一直通过，并且不被修改（见 AC-60）。
- **AC-9**：网关路由表把下列路由指向 `portfolio`：`/api/plans`、`/api/plans/{id}`、`/api/account`、`/api/ledger`、`/api/retrospect`，以及本期写接口 `POST /api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`/api/plans/{id}/stop-order`、`/raise-stop`、`/cancel`。
- **AC-10**：网关路由表把下列路由指向 `research`：`/api/watchlist`、`/api/watchlist/{ticker}`、`/api/signals/stats`、`/api/market`、`/api/backtest`、`/api/backtest/reference`、`/api/backtest/history`、`/api/runs`。
- **AC-11**：`/api/today` 指向 `portfolio` 或 `research` 之一（由架构师按"数据大头"决定并记录在 `OWNERSHIP.md`），其所需的另一服务数据优先经 `internal/clients/<服务>` 取；确需直接读库的在 `OWNERSHIP.md` 登记。
- **AC-12**：网关测试覆盖：对 AC-9、AC-10、AC-11 列出的每条路由，起一对假的 Go 上游与假的 Python 上游，断言请求到达的是 Go 上游而不是 Python 上游；同时断言 `/api/briefs`、`/api/briefs/latest`、`/api/briefs/{session}`、`/api/chats*`、`/api/settings*` 和一个任意未登记路径仍到达 Python 上游。
- **AC-13**：一个路由路径上方法不同时去向可以不同：例如 `PUT /api/settings` 仍到 Python，而 `GET /api/plans` 到 Go。网关测试至少覆盖一对这样的同路径异方法情形（`/api/plans/{id}` 的 GET 与其他未登记方法，或同等情形）。
- **AC-14**：Go 服务不可达时，经网关访问返回的状态码与错误体与第 0 期"上游不可用"约定一致（502，沿用现有错误体），不会回落到 Python 去答。

### 4.3 GET 接口移植（US-2、US-3、US-5）

- **AC-15**：`GET /api/plans?group=holdings|pending|ended&limit=N`：三个 group 的响应与对应快照等价；缺省 `group=holdings`、`limit=20`；`group` 不在三者之中返回 400，错误体为 `{"error": "invalid_argument: group 需为 holdings、pending、ended 之一"}`；`limit` 不在 1–100 返回 400，错误体为 `{"error": "invalid_argument: limit 必须是 1–100 之间的整数"}`。
- **AC-16**：`GET /api/plans/{id}`：存在的计划与快照等价（含 `events`）；不存在的 id 返回 404、错误体 `{"error": "unknown_plan"}`。
- **AC-17**：`GET /api/ledger`：缺省 `limit=20`，响应与快照等价；`limit` 不在 1–100 返回 400，错误体 `{"error": "invalid_argument", "detail": "limit 必须是 1–100 之间的整数"}`（沿用 Python `ok_or_error` 的拆分格式）。
- **AC-18**：`GET /api/account`、`/api/retrospect`（含 `limit`、`week` 参数）、`/api/today`、`/api/watchlist`、`/api/watchlist/{ticker}`（存在与 404 各一）、`/api/signals/stats`、`/api/market`、`/api/backtest`、`/api/backtest/reference`（带 `plan_id=` 与不带的情形）、`/api/backtest/history`、`/api/runs`：对应快照等价；各接口在 Python 里已有的参数校验与错误响应（状态码与错误体）同样一致。
- **AC-19**：没有任何成功运行记录时（`no_run`），依赖运行记录的接口返回与 Python 相同的 404 与错误体 `{"error": "no_run"}`；有测试用空运行记录的种子覆盖。
- **AC-20**：金额与价格字段的序列化与 Python 一致（Decimal 序列化成字符串、去尾零/取到分的规则与 Python 一致）；有测试对快照里每个金额字段逐字相等，不得出现 float 舍入差。
- **AC-21**：每个已移植 GET 都有 Go handler 测试：对同一份种子数据（与导出快照用的同一份，来自 `tests/seed_support.py`）请求接口，断言响应 JSON 与 `contracts/http/` 对应快照等价；数据库测试在设了一次性库变量时不被跳过。
- **AC-22**：快照目录之外的多余字段、缺失字段、值类型不同（如字符串 vs 数字）都会使测试失败；有一个自检测试证明等价比较确实会在这三种情形下判失败。

### 4.4 接口快照补齐（US-5）

- **AC-23**：`scripts/contracts/export_http.py` 新增并导出这些快照到 `contracts/http/`：`GET /api/plans` 的三个 group（`group=holdings`、`pending`、`ended`）、`GET /api/retrospect?week=…`、`GET /api/backtest/reference?plan_id=…`（至少一个存在的计划与一个不带参数或不存在的情形，与 Python 实际行为一致）、`GET /api/briefs/{session}`、`GET /api/chats/{id}`、`GET /api/chats/{id}/calls`。
- **AC-24**：重新运行导出脚本两次，`contracts/http/` 下全部文件内容完全相同（可重复导出）；`contracts/README.md` 中的快照数量与清单更新为实际数量。
- **AC-25**：已有的 21 份快照内容不变（除非 Python 行为本身有变，则同一提交里说明原因）。
- **AC-26**：`/api/briefs/{session}`、`/api/chats/{id}`、`/api/chats/{id}/calls` 的快照用于前端对话历史页面的测试夹具与网关转发测试，不要求 Go 实现这三个接口。

### 4.5 前端只读页面（US-6）

- **AC-27**：`frontend/` 的 hash 路由与 `web/src/lib/router.ts` 一致：`#today`、`#account`、`#market`、`#plans`、`#plans/{正整数}`、`#watch`、`#watch/{TICKER}`、`#retrospect`、`#backtest`、`#jobs`、`#chat/{id}`、`#_ui`；无法识别的地址落到首页；计划 id 非正整数、ticker 不合法、多余路径段、非法编码都按 `web/` 的规则处理。有路由测试逐一断言这些输入的解析结果，且与 `web/src/lib/router.test.ts` 的用例同值。
- **AC-28**：壳与导航：左侧导航与顶栏的入口、顺序、文案与 `web/` 一致；浅/深色主题切换可用；窄屏下抽屉行为与 `web/` 一致（沿用第 0 期的三栏壳）。
- **AC-29**：每个页面对每个数据块覆盖五态（加载中、无数据、没算、降级、失败）中它在 `web/` 里有的那些态，用相应的接口响应夹具与错误响应夹具做组件测试。
- **AC-30**：今日、计划列表（三个 group 的切换）、计划详情（含事件时间线、止损单状态、下一步操作）、关注列表、个股页、账户（只读部分：总览、持仓、仓位占比、近期账本）、市场、复盘（含按周查看）、回测（总览、参照、历史）、任务（运行记录）页面都能用快照夹具渲染，并在渲染结果里能找到夹具里的每个关键数值与文案（组件测试断言）。
- **AC-31**：对话历史页（只读）按接口契约渲染对话列表、对话详情与工具调用列表；请求经网关到 Python；本期没有发消息、取消等入口。设置页（只读）渲染设置值与可选项。
- **AC-32**：组件画廊 `#_ui` 在 React 版里存在，展示令牌、`docs/design-system.md` 组件清单里的全部通用层组件、状态词汇、领域原语、数据块五态、图标，浅/深色可切换；画廊的组件覆盖由测试断言与组件清单的名字一一对应。
- **AC-33**：组件按 `docs/design-system.md` 的组件清单用 shadcn/ui 实现；`frontend/` 的设计守护测试（原色类名、十六进制与 `rgb()` 字面量、emoji、`<style>` 块、裸 `<button>`、`dangerouslySetInnerHTML`、原生 `confirm` / `alert` / `prompt` 等）一直通过，且守护规则未被削弱。
- **AC-34**：页面请求只经 API 客户端打到 `/api/*`（同源，由网关或 Vite 代理转发），不直连 8792、8793；前端测试断言不存在对这两个端口的硬编码。

### 4.6 写接口移植（US-7、US-8、US-10）

- **AC-35**：`POST /api/trades`、`/api/cash-flows`、`/api/reconcile`、`/api/voids`、`POST /api/plans/{id}/stop-order`、`/raise-stop`、`/cancel` 由 `portfolio` 实现。每个接口沿用 Python 的契约：请求键集合严格（缺必填键返回 400 `missing_argument`，多余键返回 400 `unknown_argument`），`confirmed` 缺省或为假时只返回预览（`{"write": false, "preview": …}`）、不写库，`confirmed` 为真时才写；`request_id` 幂等：同一个 `request_id` 重放返回与首次相同的结果，不重复写入。
- **AC-36**：每个写接口至少有一个成功用例与一个报错用例的 handler 测试（包括错误码与错误体逐字与 Python 一致，如 `invalid_kind`、`invalid_argument`、`unknown_plan` 等；`NOT_FOUND_CODES` 对应 404，其余校验错误 400）。
- **AC-37**：一个接口一个事务：写入过程中任一步失败，该次请求对库的所有改动回滚，库内容与请求前一致；有测试在写入中途注入失败（或使用必然在后半段失败的输入）断言回滚。
- **AC-38**：`POST /api/trades` 的业务规则与 Python 一致：买入可关联计划、补录或加仓，卖出推进到平仓，买入返回止损单指令；会使持仓不合法的卖出被拒绝，返回与 Python 相同的错误码。
- **AC-39**：`POST /api/cash-flows`：`kind` 限 `opening / deposit / withdrawal / adjustment`，`adjustment` 可为带符号金额、其余只能为正；同一时间只有一笔有效期初；非法 `kind` 返回 400 `invalid_kind`。
- **AC-40**：`POST /api/reconcile` 写对账记录并返回它与算出总资产的差额；`POST /api/voids` 作废一笔成交或出入金，作废前验证剩余记录仍能算出合法持仓，追加作废记录而不是删除原记录；`kind` 只能是 `trade` 或 `cash_flow`，`target_id` 必须是整数。
- **AC-41**：`stop-order`：挂单价必须等于计划当前止损，确认时记下当前持仓股数并清掉"止损单数量待改"标记；`raise-stop`：只对 `open` 计划，新止损必须高于当前止损且低于最新收盘；`cancel`：只取消待入场计划，可带 `reason`。各自的拒绝情形返回与 Python 相同的错误码与错误体。
- **AC-42**：`PUT /api/settings` 保持由 Python 处理：网关测试断言它到达 Python 上游；Go 服务没有该路由。

### 4.7 金样（US-10）

- **AC-43**：新增 `scripts/contracts/export_golden.py`，为本期移植进 `internal/domain/{account,plan,basis,targets,retrospect}` 的执行侧纯函数导出 `contracts/golden/<模块>/<用例>.json`；输入取自现有 Python 测试夹具，不含真实账户数据；脚本只接受本机 55433 的一次性库（若脚本不需要库则不连库），与 `export_http.py` 同样的防护。
- **AC-44**：每个被移植的执行侧纯函数至少有一份金样；每份金样含输入与期望输出，Decimal 值一律用字符串；脚本自带测试（`scripts/contracts` 下）通过。
- **AC-45**：Go 的 `internal/domain/*` 测试读取同一份 `contracts/golden/**` 逐份断言：Decimal 按字符串逐字相等（含尾零与舍入方式 `ROUND_HALF_EVEN` / `ROUND_HALF_UP` 与 Python 一致）；若 Python 里本来是 float，则按相对误差 1e-9。金样文件缺失或没被读取时测试失败。
- **AC-46**：重复运行 `export_golden.py` 两次，`contracts/golden/` 内容完全相同；`contracts/README.md` 增加金样一节（用法与格式）。
- **AC-47**：运行一在 `internal/domain/` 里只改 `account`、`plan`、`basis`、`targets`、`retrospect` 五个子包；若需要分析侧函数（如日历、指标），在自己的包里写一份，并在 `03-coding-*.md` 列出"合并时待去重"清单。

### 4.8 写操作对照（US-10）

- **AC-48**：新增对照工具（脚本或测试，放 `.local/` 之外的可提交位置，由架构师定）：在两个同种子的一次性库（本运行专用库 `workbench_test_p12` 与自建 `p12_<名字>` 库）里，Python 与 Go 各执行同一个写操作序列，然后比对写后相关表内容，排除自增 id 与时间戳后完全一致。
- **AC-49**：序列里每个写接口至少一个成功用例和一个报错用例（共 7 个接口，≥ 14 个用例）；报错用例同时比对两边的状态码与错误体，并断言报错后库内容无变化。
- **AC-50**：序列覆盖一次幂等重放（相同 `request_id`）、一次未 `confirmed` 的预览（库不变）、一次"买入后卖出推进到平仓"、一次"记出入金后作废"（对应 spec §7 第 2 期验收的操作）。
- **AC-51**：对照工具运行结果（逐表一致或差异清单）写入运行文档；差异必须逐条修掉或写明原因，最终差异为零。工具运行时自动检查数据库地址，指向非一次性库时直接拒绝执行。

### 4.9 前端写操作（US-7、US-8、US-9）

- **AC-52**：成交（买入/卖出，含关联计划、手续费、备注）、出入金（四种 kind）、对账表单的字段、校验提示、必填项、默认值与 `web/src/lib/home/{TradeForm,CashFlowForm,ReconcileForm}.svelte` 一致；提交先发一次不带 `confirmed` 的请求取得预览并在对话框里展示，用户确认后再带 `confirmed: true` 与同一个 `request_id` 提交。组件测试断言这两步请求的内容。
- **AC-53**：作废：可在账本记录上发起，选择 `kind` 与 `target_id`，要求确认对话框；确认前不发起写请求。止损单确认、上移止损、取消计划：各自在计划卡片/今日操作里有入口，行为与 `web/src/lib/home/{PlanCard,TodayActions}.svelte` 一致，需经确认对话框（用设计系统的确认对话框组件，不用原生 `confirm`）。
- **AC-54**：写接口返回错误（400/404/502）时，页面用与 `web/` 一致的方式提示错误（toast 或对话框内提示），显示错误码对应的中文文案或 `detail`，表单保留用户已填内容，可重试；有组件测试覆盖 400、404、网络失败三种。
- **AC-55**：写成功后相关视图自动刷新：成交与作废后刷新今日、计划、账户、账本；出入金与对账后刷新账户与账本；止损单/上移止损/取消后刷新计划列表与详情；有测试断言刷新所对应的请求被再次发出，且页面显示新值。
- **AC-56**：设置面板与 `web/src/lib/home/SettingsSheet.svelte` 的字段与交互一致：打开时 `GET /api/settings` 与 `GET /api/settings/options` 取值，提交时 `PUT /api/settings`，成功后提示并刷新，失败时显示错误；前端测试用接口契约夹具覆盖成功与失败。
- **AC-57**：写操作入口在对应的接口还不可用（网关 502）时不会静默吞错，也不会重复提交：提交期间按钮处于禁用/进行中状态，双击只发一次请求。

### 4.10 页面对照（US-11）

- **AC-58**：构建 `web/`（产物不提交）与 `frontend/`；在同一个灌了种子数据的一次性库上，各起一套服务（Python 页面服务用非 8787 端口，本运行用 8798；Go 侧经网关 8790；Vite 5173 如需）；用无头浏览器逐页取文本或截图，比对页面上显示的数字与文字。覆盖 `#today`、`#account`、`#market`、`#plans`（含一个详情）、`#watch`（含一个个股）、`#retrospect`、`#backtest`、`#jobs` 与对话历史、设置（只读）。差异逐条列出并修掉，最终差异为零，或每条剩余差异写明原因（例如 8787 当时未运行、时间展示的时区、动态时间字段）。对照记录写入运行文档。
- **AC-59**：对照使用的库在运行前后行数一致（页面对照期间两边都只读），并在记录里写明库名与端口。

### 4.11 约束、收尾与全量测试（US-11、US-12）

- **AC-60**：本运行没有修改第 3 期运行负责的路径：`backend/internal/marketdata/**`、`backend/internal/research/{model,repository}/**`、research 的计算侧、`backend/internal/domain/{calendar,indicators,signals,checkup,swings,regime,rules,backtest}/**`、`backend/cmd/ia/**`、`backend/internal/archtest/**`；`git diff --name-only` 对基线提交的结果里没有这些路径。共享文件（`backend/go.mod`、`go.sum`、`internal/platform/config`、`OWNERSHIP.md`、`backend/README.md`、文档）只追加、不重排、不删对方内容。
- **AC-61**：本运行没有修改 `investment_assistant/`（Python 业务代码）、`web/` 源码、`migrations/`；`git diff --name-only` 里没有这些路径（`scripts/contracts/` 与 `contracts/` 的改动除外，它们属于本运行范围）。
- **AC-62**：所有测试、导出脚本与服务只指向一次性库：`INVESTMENT_ASSISTANT_DATABASE_URL` 仅可显式赋为一次性库地址；仓库与运行目录里没有指向真实库的配置；运行结束后自己建的 `p12_*` 库已删除；运行没有停止、重启或连接 8787 与共用的 55433 PostgreSQL 实例（不在该实例上 initdb 或停它）。
- **AC-63**：运行目录 `docs/team/<id>/` 下只有文档与小文件；临时库数据、编译产物、日志、截图、临时脚本都在 worktree 的 `.local/` 下（被 git 忽略）。
- **AC-64**：`backend/scripts/dev.sh` 一次起全部已有服务（`gateway`、`marketdata`、`research`、`portfolio`），默认端口 8790、8791、8792、8793，起完之后经 8790 访问 `/healthz` 与一个已移植 GET 与一个转 Python 的路径行为正确；任一服务起不来时脚本返回非零并清掉已起的子进程；Ctrl-C 时一起退出。
- **AC-65**：文档与代码同一提交更新：`backend/README.md`（服务、端口、路由表、环境变量）、`backend/OWNERSHIP.md`（本期各表的写归属与登记的直读，如有）、`frontend/README.md`（页面、路由、写操作与设置面板）、`contracts/README.md`（快照数量与清单、金样一节）、`docs/getting-started.md`（怎么在本机起 Go 服务与前端）、`docs/roadmap.md` 第 12 步状态；`docs/README.md` 的索引与分类按其维护规则同步。文案为简体中文，所有结构图/流程图用 mermaid。
- **AC-66**：`cd backend && go vet ./... && go test ./...` 全部通过，且设了 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`（指向 `workbench_test_p12`）时数据库相关测试没有被跳过（输出里没有 skip 的 DB 测试）。
- **AC-67**：`cd frontend && npm test && npm run build` 全部通过，包含设计守护测试与路由、组件、API 客户端测试。
- **AC-68**：Python 离线全量 pytest 与一次性库全量 pytest 都通过，通过数与第 0 期基线一致（基线数字由收尾 Task 记录在运行文档里）；用借用的 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 解释器只执行、不安装依赖，不复制 `.env`。
- **AC-69**：`archtest` 在本运行结束时通过：服务之间不互相导入、分层规则不被违反；新增的服务包不需要放宽任何规则。
- **AC-70**：提交信息结尾带 `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`，提交按"主干开发为主"约定直接在当前分支上做、不改写已有提交。

## 5. 假设与待确认

**假设（我已按这些写 AC，审批时请看）**

1. **`/api/today` 的归属**：spec §12.2 只说拼装接口归"数据大头"，没点名。我没在 PRD 里钉死，AC-11 只要求它落在 `portfolio` 或 `research` 之一，由架构师决定并登记。
2. **错误体细节取自 Python 现状**：AC-15 的整句字符串 `{"error": "invalid_argument: …"}` 与 AC-17 的拆分格式 `{"error": "invalid_argument", "detail": …}` 是我在 `routes/plans.py` 与 `deps.ok_or_error` 里看到的两种不同写法，Go 要逐字保留这个不一致。其余接口的错误体以快照与对照测试为准，没有逐条在 PRD 里穷举。
3. **写接口契约**：我按 `deps.forward` 与 `toolsurface` 的现状把"键集合严格、未 `confirmed` 只预览、`request_id` 幂等"当作契约写进 AC-35；`toolsurface` 里个别函数（`record_trade`）的细节我只读了签名与说明，具体规则以 Python 行为为准，由写操作对照判定。
4. **页面对照的 Python 侧**：线上 8787 当时没在运行（spec §12.3），对照对象是临时 Python 页面服务（8798，灌种子数据的一次性库），记录里写明。
5. **"与 Python 一致"的比较口径**：易变字段（生成时间等）沿用第 0 期导出脚本的抹平规则，不另造新规则；若发现某字段需要新增抹平规则，在运行文档里列出。
6. **写操作对照的"相关表"**：由架构师按 `OWNERSHIP.md` 登记的本期写入表确定，我没有逐表列出；对照时排除自增 id 与时间戳（`created_at` 一类）。
7. **前端的"对话历史（只读）"**只做列表、详情与工具调用列表，不含新建对话、发消息、取消；这些入口在 React 版里不出现（第 4 期做）。
8. **React 页面的视觉细节**：以 `docs/design-system.md` 与令牌为准，不要求像素级一致；AC-58 只比较文本与数字，不比较布局。
9. **通过数基线**：Python 的"与基线一致"取第 0 期收尾时的通过数，具体数字由收尾 Task 在本运行里先跑一遍记录下来。

**需要用户在审批时确认的点**

- **U-1**：AC-45 里"Python 里本来是 float 的结果按相对误差 1e-9"来自 spec §6.1，执行侧纯函数大概率全是 Decimal；如果有 float 结果且容差需要调，请在审批时说。
- **U-2**：AC-58 的页面对照要求"差异为零或逐条说明原因"。如果你希望更严（例如每条差异都必须修掉、不接受"说明原因"），请在审批时说。
- **U-3**：AC-62 要求运行结束时删除自己建的 `p12_*` 库，但专用库 `workbench_test_p12` 是否保留给合并后的验收用？默认保留。
- **U-4**：对照与对比用的一次性库在 55433 的共用 PostgreSQL 上，两个并行运行用同一个实例；若第 3 期运行占用实例导致本运行失败，按"硬约束"处理还是你另行安排？默认只重试，不去动对方的库。
