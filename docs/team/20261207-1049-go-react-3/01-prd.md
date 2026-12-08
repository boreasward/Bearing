# PRD：迁移到 Go + React 第 3 期——采集与事实任务

> 来源：`input.md`、迁移设计 `docs/specs/2026-12-05-go-react-migration-design.md`（§6、§7、§11、§12）。本文只写需求，不写实现方案。

## 1. 目标

把投资助手的**数据采集、分析计算、事实任务与回测**从 Python 移植到 Go，并证明 Go 版与 Python 版结果一致：

1. 先修第 0 期全量审查留下的三个问题（Yahoo 封装的空 adjclose、`archtest` 传递依赖、Yahoo Ticker 复用）。
2. `marketdata` 服务能自己采集：抓取策略、9 个数据源适配器、采集注册表、与 Python 一致的写库行为，并提供内部采集接口。
3. 分析侧纯函数（calendar、indicators、signals、checkup、swings、regime、rules、backtest 含 backtest_stats）在 Go 里与 Python 数值一致，用金样证明。
4. `ia facts run / show / backtest-fetch / backtest-run` 的参数、输出、退出码与 Python 一致，草稿简报写到同样的位置、同样的格式。
5. 交付采集对照与影子运行工具，在一次性库上做到零差异；真实库上连续 5 个交易日的影子运行由用户在合并后安排。

线上仍由 Python 采集并出简报；Go 版本期只在一次性库上运行，不推送 Discord。

## 2. 非目标

- 不改任何 Python 业务代码、`web/`、`migrations/`；不加 gorm AutoMigrate。
- 不碰线上服务（8787）、LaunchAgent / systemd 定时任务、真实数据库；不重启任何线上进程。
- 不做真实库的 `pg_dump`，也不在本运行里做"连续 5 个交易日"的影子运行（合并后由用户安排）。
- 不给 `research` 加 HTTP 接口（事实任务只经 `ia facts` 触发）；不做第 1+2 期的接口、页面、写操作。
- 不移植 Pi 运行时、MCP 工具面、对话、每日任务、Discord 通知（第 4、5 期）。
- 不改线上调度，不让 Go 版接管定时任务。
- 不改第 1+2 期运行负责的目录与文件（见 `input.md`「文件归属」）。
- 不放宽任何比对标准：不加容差（办法 A 的 `adj_close` 相对容差 5e-6 除外）、不删用例、不把失败改成跳过。

## 3. 用户故事

| 编号 | 故事 | 对应验收标准 |
| --- | --- | --- |
| US-1 | 作为维护者，我想先修掉第 0 期审查遗留的三个问题，以便后面的采集和架构检查建立在可靠的地基上 | AC-1 ~ AC-6 |
| US-2 | 作为用户，我想让 Go 版的 `marketdata` 用与 Python 相同的抓取策略和适配器采集数据并写库，以便 Go 版采到的数据与线上一致 | AC-7 ~ AC-13 |
| US-3 | 作为维护者，我想让分析侧的纯函数在 Go 里与 Python 数值一致，并有金样守住，以便后续改动不会悄悄改变数字 | AC-14 ~ AC-18 |
| US-4 | 作为用户，我想用 `ia facts run / show` 在一次性库上跑事实任务，得到与 Python 逐项相同的草稿简报、体检、信号与计划复查，以便确认 Go 版可以替代 Python 版 | AC-19 ~ AC-23, AC-26, AC-27 |
| US-5 | 作为用户，我想用 `ia facts backtest-fetch / backtest-run` 补数据并重放回测，结果与 Python 一致，以便回测能力不因迁移而变 | AC-24, AC-25 |
| US-6 | 作为用户，我想在同一组股票、同一天上对照 Python 与 Go 的采集结果，以便知道 Go 采集有没有丢数据或改口径 | AC-28 ~ AC-30 |
| US-7 | 作为用户，我想有一个影子运行工具：给一个 `pg_dump` 文件和交易日，就还原到两个一次性库、两边各跑一遍并输出差异报告，以便合并后在真实库 dump 上连续 5 个交易日验证 | AC-31 ~ AC-35 |
| US-8 | 作为后来的维护者与运维者，我想让文档写清采集、事实任务、`ia facts`、金样、影子运行怎么用，以便不看代码也能操作 | AC-36 |
| US-9 | 作为用户，我想让本运行严格守住不碰线上、不碰真实库、不碰对方目录、不放宽比对的约束，以便它可以安全地与第 1+2 期运行并行并合并 | AC-37 ~ AC-43 |

## 4. 验收标准

> 判定方式写在每条末尾。「一次性库」指 `127.0.0.1:55433` 上的 `workbench_test_p3` 或 `p3_*` 库；「离线测试」指不联网即可通过的 Go 测试。

### 4.1 第 0 期审查遗留（最先完成，各带测试）

- **AC-1**　Yahoo 返回的某根日线 `adjclose` 为 null 而 `close` 不为空时，Go 封装不返回该行，并把该日期计入跳过日期，与 Python `normalize_history` 对同一份原始数据的结果一致。判定：新增离线测试（构造 adjclose 为 null 的 chart 响应），断言返回行数、跳过日期与 Python 对同一输入的结果相同；`yahoo.go` 里不再有"把 `AdjClose` 当作 `Close`"的情形被收下。
- **AC-2**　上述差异与处理方式写进 `docs/operations/go-yfinance-parity.md` 的「已知差异」。判定：文档中能找到该条目，写明 go-yfinance 的行为、Go 封装的处理、Python 的规则。
- **AC-3**　`archtest` 对 `internal/marketdata/datasource/**` 与 `internal/domain/**` 按 `go list -deps` 的**传递依赖**检查：`datasource` 只允许导入 `internal/platform` 下不碰库的包，并且传递依赖里不得出现 `database/sql`、pgx、gorm；`domain` 传递依赖里不得出现 gorm。判定：`cd backend && go test ./internal/archtest/...` 通过。
- **AC-4**　`archtest` 有反例测试：构造一个**经中间包间接**导入 gorm（或 `database/sql`、pgx）的 `datasource` / `domain` 样例包，检查必须报错；`datasource` 间接导入 `platform` 下碰库的包（如 `platform/db`）也必须报错。判定：反例测试通过（即检查器确实报出违规），并且正例（真实代码）无违规。
- **AC-5**　Yahoo 数据源不再每次调用都新建 Ticker 与 AuthManager：同一代码的多次调用复用同一个 Ticker（或全部共用一个 AuthManager），cookie 与 crumb 不重复获取；并发调用时不会互相覆盖共享 client 的 cookie。判定：离线测试断言多次调用同一代码时只创建一次 Ticker（或只取一次 crumb）；并发调用的测试在 `go test -race` 下通过。
- **AC-6**　批量采集前做过一次低并发压测，结果写进 `docs/operations/go-yfinance-parity.md`：记录代码数量、并发数、总耗时、成功 / 失败 / 限流（429）次数。判定：文档里有该小节且含这些数字；压测代码用 build tag 与默认测试隔开，默认 `go test ./...` 不联网。

### 4.2 采集（`marketdata` 服务）

- **AC-7**　`internal/platform/httpx` 提供抓取策略，行为对齐 Python `core/http.py` 与 `data/fetch_policy.py`：超时、重试（次数上限与退避）、可重试状态码、代理（读环境变量）、抓取记录。判定：离线测试（本地假服务器）覆盖超时、可重试状态码重试到上限后失败、不可重试状态码立即失败、经代理访问、429 映射为 `rate_limit` 类错误；每个断言的预期值与 Python 对应测试（如 `tests/test_fetch_call_sites.py`、`tests/test_fetch_policy*.py`）一致。
- **AC-8**　`internal/marketdata/datasource/` 下有 9 个适配器的 Go 版：bars、news、earnings（含 Nasdaq 兜底）、sec_filings（Python 的 `sec_listing`）、sec_text、fundamentals、sector、fred、universe；其中 yahoo 相关的用已有封装。每个适配器在录好的离线夹具上产出的行，与 Python 适配器在同一夹具上产出的行一致。判定：每个适配器至少一个离线测试通过，夹具纳入仓库；Go 与 Python 对同一夹具的产出以文件形式对照一致（不含账户数据与个人联系方式）。
- **AC-9**　bars 适配器处理"Yahoo 在拆股前一晚改口径"的情形，结果与 Python 一致。判定：离线测试用拆股前夜的夹具，断言 Go 的产出行（含 `adj_close`、拆股系数）与 Python 对同一夹具的产出一致。
- **AC-10**　采集注册表与 Python `data/registry.py`、`facts/collect.py` 一致：每日系列 `DAILY_FAMILIES = universe, bars, earnings, sector, fred, news, sec_filings, fundamentals`（顺序一致）、补充系列 `EXTRA_FAMILIES = news, sec_filings, fundamentals`，各系列使用的并发 worker 配置（Yahoo 系列、SEC 系列、其余为 1）与 Python 一致，采集目标集合（关注池 ∪ 持仓 ∪ 有效计划的代码 ∪ 行业 ETF）与 Python 一致。判定：离线测试断言系列列表、顺序、worker 配置；在同一份种子库上 Go 与 Python 算出的目标集合相同。
- **AC-11**　Go 采集的写库行为与 `data/repo.py` 一致：写同样的表、同样的去重与覆盖规则、每次写一条 `data_fetch_runs`（含 inserted / existing / 失败种类等字段）。判定：用同一批夹具行，Go 与 Python 各写入一个一次性库，逐表比较写入的行与 `data_fetch_runs`：除运行 id 与时间戳类易变列外逐位相等；重复写入同一批行时，去重 / 覆盖结果与 Python 相同（含 `adj_close` 的覆盖规则）。
- **AC-12**　`marketdata` 提供内部采集接口（`POST /internal/collect` 或同类），只监听回环地址、不鉴权；`internal/clients/marketdata` 提供对应的 Go 客户端，事实任务经客户端触发采集，`research` 不直接导入 `marketdata`。判定：离线测试（假 `marketdata`）覆盖客户端的成功与失败路径；一次性库上起 `marketdata`（端口 8891）后，调接口能完成一轮采集并返回结果摘要；`archtest` 通过。
- **AC-13**　来源缺凭据时（SEC 要求带联系方式的 User-Agent、FRED 的 API key）：不发请求或返回清晰的"缺凭据"错误，不崩溃、不写入脏数据；有凭据路径用录好的离线夹具测试。代码、夹具、提交中不含任何个人联系方式或真实密钥。判定：离线测试覆盖缺凭据与有凭据（夹具）两条路径；对仓库全文检索邮箱 / 密钥样式字符串无新增命中；文档写明哪些来源只做了离线验证。

### 4.3 计算与金样（`internal/domain/` 分析侧）

- **AC-14**　`internal/domain/` 下存在 calendar、indicators、signals、checkup、swings、regime、rules、backtest（含 backtest_stats）八个分析侧子包，对外是纯函数（不读库、不联网、不读时钟），价格与金额用 `shopspring/decimal`。判定：目录与函数存在；`archtest` 确认 `domain` 不传递依赖 gorm / `database/sql`。
- **AC-15**　新增 `scripts/contracts/export_golden.py`（分析侧部分），按 spec §6.1 导出 `contracts/golden/<模块>/<用例>.json`。覆盖 `numbers_snapshot.json` 中属于分析侧、且 Python 现有函数仍能重新算出的用例（假设见 §5，共 26 个：`agent.tools.indicators.*` 2、`plans.atr14.*` 3、`rules.*` 12、`regime.*` 7、`screen.*` 2），以及 signals、checkup、swings、backtest 各自的代表性用例（每个模块至少 3 个，含正常、边界、空 / 数据不足各一类）。判定：`contracts/golden/` 下有对应文件；清单测试断言这 26 个 snapshot 键各对应一个金样文件，且上述四个模块各 ≥ 3 个文件。
- **AC-16**　Go 的 `domain` 测试读取 `contracts/golden/**` 同一份文件做断言：`Decimal` 结果按字符串逐字相等；Python 里本来是 float 的结果按相对误差 1e-9。舍入方式以 Python 为准。判定：`go test ./internal/domain/...` 通过；故意改动一个金样的值或一个 Go 实现的舍入方式，测试必须失败（在评审或 QA 时可演示）。
- **AC-17**　`numbers_snapshot.json` 的 59 个键各有明确去向，写成一份清单文档（放 `contracts/README.md` 或 `contracts/golden/` 下的说明）：已覆盖（26）、归第 1+2 期执行侧（`plans.rule_levels.*`、`plans.size.*`、`plans.validity.*` 共 8，对应 `execution/plan_levels.py`）、Python 里已无对应函数因而无法重新导出（`monthly.*`、`tracks.*`、`discipline.*`、`paper_fill.*` 共 25）。判定：清单覆盖全部 59 个键、无遗漏无重复；这一调整需用户在审批时确认（见 §5 待确认 1）。
- **AC-18**　金样输入只取现有测试夹具与 `contracts/yahoo/` 的真实日线截取，不含账户数据；`export_golden.py` 可重复运行，同样的输入重复导出后 `git diff` 无变化（易变字段已抹平）。判定：连续运行两次脚本，`git status` 在 `contracts/golden/` 下无变化；对金样文件检索账户相关字段（如真实持仓、成交、现金流）无命中。

### 4.4 事实任务与回测（`research` 计算侧）

- **AC-19**　`ia facts run [--no-collect] [--trigger scheduled|manual_batch]`：`--trigger` 默认 `manual_batch`；成功时向标准输出打印一行 JSON 结果（键与 Python `run_facts` 返回值一致）；退出码：结果 `status` 为 `ok` 退出 0，否则 1，数据库不可用退出 2（错误信息「数据库不可用：…」写标准错误）。判定：离线 / 一次性库测试断言这三种退出码、输出 JSON 的键集合，以及 `--trigger` 的非法值被拒绝。
- **AC-20**　`ia facts show [--session YYYY-MM-DD]`：打印该交易日（缺省为最新一条）运行的草稿正文并退出 0；没有运行记录时打印「还没有运行记录。」并退出 1；数据库不可用退出 2。判定：一次性库上三种情形各一个测试。
- **AC-21**　`ia facts run --no-collect` 在同一份一次性库输入上，与 Python 版产出的以下结果**逐项相同**：草稿简报（`briefs_dir/{session}.draft.md` 的内容）、`v3_checkups` 体检、`v3_signals` 信号、计划复查结论与价位、`v3_runs` 的状态与覆盖率字段（运行 id、时间戳等易变字段按影子运行工具声明的规则抹平，抹平规则写进文档）。判定：同一份种子库还原两份，一份跑 Python、一份跑 Go，影子运行工具报告差异为 0。
- **AC-22**　事实任务的错误路径与 Python 一致：缺迁移 040 或缺基准数据（SPY 等前置检查失败）时，写一条错误运行并生成错误简报，退出码 1。判定：两种缺失各一个测试，断言写入的 `v3_runs` 行与简报内容和 Python 对同一输入的结果一致。
- **AC-23**　`ia facts run`（带采集）在一次性库上能跑通：经 `marketdata` 内部接口采集，再计算并产出草稿；`marketdata` 缺失或采集部分失败时，行为与 Python 对应情形一致（运行记录里体现采集失败而不是崩溃）。判定：一次性库 + 真实 Yahoo 取数的联网测试（build tag 隔开）跑通并产出草稿；`marketdata` 不可达时的行为有离线测试。
- **AC-24**　`ia facts backtest-fetch [--only-missing]`：打印「股票池 N 只（名单日期 …）」及汇总 JSON（`bars` 的 fetched / failed、`sectors` 的 added / failed）；缺迁移 041 时打印「回测失败：数据库还没有执行迁移 041」并退出 1；`--only-missing` 只取库里还没有日线的股票，可中断后续跑。判定：离线测试覆盖输出格式、缺迁移、`--only-missing` 的目标集合；一次性库上联网小样本跑通一次。
- **AC-25**　`ia facts backtest-run`：用已补的日线重放买入信号并汇总，写一条 `v3_backtest_runs` 及其 `v3_backtest_trades`，打印结果 JSON；在同一份一次性库输入上，运行结果（汇总统计与逐笔成交）与 Python 逐项一致。判定：同一份种子库两边各跑一遍，比对 `v3_backtest_runs` / `v3_backtest_trades` 相同（运行 id、时间戳等易变列除外）；`backtest_stats` 的数值落在金样的比较规则内。
- **AC-26**　`internal/research/model`、`repository` 覆盖 research 写的表：`v3_runs`、`v3_checkups`、`v3_signals`、`v3_backtest_bars`、`v3_backtest_runs`、`v3_backtest_trades`、`watchlist_items`；事实任务写计划与计划事件、信号表属于临时例外，已按 spec §12.2 第 3 条登记在 `backend/OWNERSHIP.md`（含"第 5 期改为调 `portfolio` 接口"的说明）。判定：`OWNERSHIP.md` 的「写归属」表里能找到上述表与例外条目；仓储层有一次性库测试。
- **AC-27**　Go 版事实任务不推送 Discord、不启动 Pi、不给 `research` 新增 HTTP 路由。判定：代码中无 Discord / Pi 调用；`research` 的 `server.go` 与 `handler/` 无本运行的改动（见 AC-38）。

### 4.5 采集对照

- **AC-28**　同一组股票、同一个已收盘的交易日，Python 与 Go 各采集到两个一次性库，比对 bars 写入的行：`adj_close` 按办法 A（相对容差 5e-6），其余列逐位相等；跳过日期相同。判定：对照脚本输出报告，逐只列出行数与差异；差异数为 0。
- **AC-29**　SEC（filings 列表、filing 文本）、FRED、Nasdaq 财报日、sector、fundamentals、universe 也各取一小组样本对照，行逐位相等。缺凭据导致无法联网对照的来源，改用录好的离线夹具对照，并在文档中写明"只做了离线验证"。判定：报告里每个来源一节，标明联网 / 离线与差异数。
- **AC-30**　资讯（news）按第 0 期对照的口径比较（数量量级、标题、链接、发布时间 UTC 可解析），报告里写明口径。判定：报告中有 news 一节，列出每只股票的两边条数与口径判断。
- 对照的报告与脚本输出放 `.local/`（不进运行目录）；对照结论写进 `docs/operations/` 的文档（可并入 `go-yfinance-parity.md`）。**对不上时不自行放宽**：写清差异并以 `blocked` 交用户裁决。

### 4.6 影子运行工具（spec §6.4）

- **AC-31**　存在一个命令或脚本：输入一个 `pg_dump` 文件和一个交易日，把它还原到**两个**一次性库（自动创建 `p3_*` 库、结束时删掉自己建的库），一个上跑 Python 的事实任务、另一个上跑 Go 的（都 `--no-collect`、同样的输入），输出差异报告。判定：用法见 `go-shadow-run.md`；对一个小的 dump 运行后，库被创建、使用、清理，且 `psql -l` 里不残留 `p3_*` 库。
- **AC-32**　报告比对这些项：草稿简报正文、体检、信号、计划复查结论与价位（含 `v3_runs` 的状态与覆盖率）；报告列出每一类的比对条数与差异条数，差异以可读的字段级 diff 呈现。判定：报告样例包含这几类，每类有条数。
- **AC-33**　用种子数据加真实 Yahoo 取数构造一个交易日的输入，跑通工具并做到**零差异**。判定：QA 在一次性库上运行工具，报告差异总数为 0，退出码 0。
- **AC-34**　工具自带反例验证：人为在其中一边改一个字段（例如一条信号的价格），工具必须报告差异并以非零退出码结束。判定：有对应测试或自检命令，演示后差异被报出、退出码非 0。
- **AC-35**　工具默认不会连接真实库：只接受显式传入的一次性库地址或自己创建的 `p3_*` 库；检测到目标库不在一次性库范围时拒绝执行。判定：传入真实库地址（以名称而非真实凭据构造的样例）时工具拒绝并报错，有测试；整个运行内没有对真实库的任何连接或 dump。

### 4.7 文档

- **AC-36**　文档与代码同一提交更新：`backend/README.md`（采集、事实任务、`ia facts`、影子运行工具）、`backend/OWNERSHIP.md`（新增表归属与临时例外）、`contracts/README.md`（金样：怎么导出、怎么比较、59 键清单）、新增 `docs/operations/go-shadow-run.md`（影子运行怎么做、怎么读报告、合并后如何用真实库 dump 连续跑 5 个交易日）、`docs/roadmap.md` 第 12 步状态；`go-yfinance-parity.md` 含 AC-2、AC-6 的内容。新增文档用简体中文，图一律 mermaid。判定：上述文件存在且包含对应内容；文档中的命令能在一次性库上照做通过。

### 4.8 约束与全局验收

- **AC-37**　不改 Python 业务代码、`web/`、`migrations/`，不加 gorm AutoMigrate。判定：`git diff <基线提交>..HEAD --stat` 在 `investment_assistant/`、`web/`、`migrations/` 下无改动；全仓检索 `AutoMigrate` 无命中。（新增 `scripts/contracts/export_golden.py` 与影子运行用的脚本属于允许范围。）
- **AC-38**　文件归属：本运行的改动不触碰 `backend/internal/portfolio/**`、`backend/internal/research/view/**`、research 的 `server.go` / `handler/`、`backend/internal/clients/{portfolio,research}/**`、`backend/internal/domain/{account,plan,basis,targets,retrospect}/**`、`backend/internal/gateway/**`、`backend/scripts/dev.sh`、`frontend/**`、`contracts/http/**`、`scripts/contracts/export_http.py`；共享文件（`go.mod`、`go.sum`、`internal/platform/config`、`OWNERSHIP.md`、`backend/README.md`、文档）只追加、不重排、不删别人的内容。判定：`git diff <基线提交>..HEAD --name-only` 逐项对照上述清单无命中；共享文件的 diff 只有新增行。
- **AC-39**　运行目录 `docs/team/<id>/` 只含文档与小文件；临时库数据、编译产物、日志、导出的大文件、临时脚本都放在 worktree 的 `.local/`，且不被提交。判定：运行目录下没有单个超过 1 MB 的文件和二进制；`git status` 无 `.local/` 内容被跟踪。
- **AC-40**　端口与库：本运行起服务只用 gateway 8890、marketdata 8891、research 8892、临时 Python 服务 8898；数据库只用 `workbench_test_p3` 与自建的 `p3_*` 库，结束时删掉自己建的库，不 initdb、不停共用的 PostgreSQL。判定：配置与脚本里没有 879x 与 8787 的占用；`psql -l` 无残留 `p3_*` 库；`INVESTMENT_ASSISTANT_DATABASE_URL` 只被显式赋成一次性库地址。
- **AC-41**　`cd backend && go vet ./... && go test ./...` 通过（设置 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL` 后数据库测试不被跳过；联网测试用 build tag 隔开，默认不运行）；`archtest` 所有规则一直通过（服务之间不互相导入、只有 yahoo 封装能导入 go-yfinance、`domain` 不导入 gorm）。判定：在 `workbench_test_p3` 上运行，退出码 0，输出中数据库测试的跳过数为 0。
- **AC-42**　Python 离线全量 pytest 与一次性库全量 pytest 都通过，且通过数与开工时记录的基线一致（本运行不改 Python，通过数不应变化）。判定：开工时先在同一环境记录基线通过数，收尾时重跑，两次通过数相同、无新增失败。
- **AC-43**　比对不放宽：本运行没有新增任何容差（办法 A 的 `adj_close` 5e-6 除外）、没有删除或跳过的比对用例；如有对不上，写明差异并停在 `blocked`。判定：评审时检索新增的容差常量与 `t.Skip` / skip 标记，除 build tag 隔开的联网测试与缺凭据的显式说明外无新增；结果文件里没有"已自行放宽"的表述。

## 5. 假设与待确认

### 5.1 做过的假设

1. **金样"覆盖 `numbers_snapshot.json` 全部 59 个用例"按可行范围解读。** 查证结果：该文件里只有 26 个键（`agent.tools.indicators.*` 2、`plans.atr14.*` 3、`rules.*` 12、`regime.*` 7、`screen.*` 2）在 Python 里仍有对应函数、属于分析侧；`plans.rule_levels.* / size.* / validity.*` 共 8 个对应 `execution/plan_levels.py`，归第 1+2 期的 `domain/plan`；`monthly.*`（9）、`tracks.*`（5）、`discipline.*`（2）、`paper_fill.*`（9）共 25 个来自已删除的 v2 代码，仓库里已无对应函数，无法用 Python 重新导出，本期也没有对应的 Go 模块。AC-15、AC-17 据此写成"26 个 + 去向清单"。需要用户确认。
2. **`paper_fill` 用例不再作为本期金样。** `input.md` 的现有金样列表里提到了 `paper_fill`，但因 Python 现已无该函数，按假设 1 处理；若用户希望保留这 9 个冻结的结果，可以让 Go 测试直接读 `numbers_snapshot.json` 当静态标准答案（不属于重新导出的金样）。
3. **"逐项相同"允许抹平易变字段**：运行 id（`v3-YYYYMMDDHHMMSS-<8 hex>`）、各类时间戳、自增主键。抹平规则写进影子运行工具与 `go-shadow-run.md`，并出现在报告里；除此之外不得抹平任何字段。
4. **采集对照用已收盘的过去交易日**，避免两次采集的时间差让当日未收盘的行不同。"同一天"指同一个已收盘交易日的截止日期。
5. **内部采集接口形式**取 `POST /internal/collect`（`input.md` 允许"或同类"）；请求与响应的具体字段留给架构师定义，但必须能表达"采集哪些系列、哪些目标、结果摘要"。
6. **草稿简报位置与格式**沿用 Python：`briefs_dir/{session}.draft.md`，内容由与 `render_brief` 等价的渲染产出；`briefs_dir` 取现有配置项，一次性库测试时指向 `.local/` 下的目录。
7. **Python 一侧的运行**借用主检出 `/Users/chenjianrui/workspaces/investment-assistant/.venv` 的解释器（只执行、不安装），对一次性库运行，不改 Python 代码。
8. **SEC / FRED 的联网对照**只在运行环境里提供了合规的 User-Agent / API key（通过环境变量，由用户或编排者注入）时才做；否则改为离线夹具验证并在文档里注明。运行里不复制主检出的 `.env`。
9. **Python 通过数基线**在开工时（第一个 Task 之前）于同一环境记录，写进收尾文档，作为 AC-42 的比较对象。
10. **影子运行工具的形式**（Go 子命令还是脚本）留给架构师；它只要满足 AC-31 ~ AC-35。放在 `cmd/ia` 之下属于本运行的归属，放在 `scripts/` 之下也可。
11. **"代表性用例"的数量**取每个模块至少 3 个（正常 / 边界 / 空或数据不足），实际数量由架构师按 Python 现有测试夹具调整，不得少于此。

### 5.2 待用户确认

1. **金样范围**（假设 1、2）：同意"26 个分析侧用例 + 去向清单"，把 8 个执行侧用例交给第 1+2 期、把 25 个 v2 遗留用例视为无需迁移吗？如果不同意，需要告诉我们这 25 个用例应以什么为标准答案。
2. **易变字段抹平**（假设 3）：运行 id 与时间戳类字段允许抹平，是否认可？
3. **SEC / FRED 凭据**（假设 8）：本运行是否能拿到合规的 User-Agent 与 FRED key（经环境变量注入）？拿不到则这两个来源只做离线验证。
4. **Python 通过数基线**（假设 9）：用户是否有已知的基线数字？没有的话以开工时现测的为准。
