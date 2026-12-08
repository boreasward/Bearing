# 文档索引

建议按这个顺序读：[roadmap.md](roadmap.md) 看 v3 走到哪一步；v3 的设计见 [specs/](specs/)、实施 plan 见 [plans/](plans/)；怎么在本机跑起来见 [getting-started.md](getting-started.md)。

## 系统现在是什么样

v4（迁移到 Go + React）第 0 期至第 5 期（只读页面、写操作与账户、采集与事实任务、工具面与对话、每日任务与部署模板）的代码在 `backend/`、`frontend/`、`contracts/`（各自带 README），Go 版对话的运行见 [go-agent](operations/go-agent.md)，每日任务见 [go-daily](operations/go-daily.md)，切换手册见 [go-cutover](operations/go-cutover.md)（尚未执行）；线上仍是下面说的 Python 版。

v3 重做进行中。旧系统（v2）已在 2026-11-06 移除，仓库里是 v3 的事实层与工具面、数据层与推导层、前端组件层和一个服务外壳；v3.1（已上线，定时验收待观察）在外壳上加了页面与对话，并新增计划线、止损纪律、账户与每日简报；v3.2（2026-11-09 已迁移并重载页面服务，待观察真实运行）在 v3.1 之上加检验与复盘、研究与跟踪、页面的时间控件与金额。v3.2.1（2026-11-09 已发布：迁移 036、重建前端并重载服务、真实 Pi 冒烟通过）把页面换成对话居中的三栏工作台，并给 35 个工具加数据快照卡。v3.2.2（2026-11-10 已发布：重建前端并重载服务、真实页面核对）把「今日」「账户」拆成卡片，并在抽屉里加只读的工具面板。v3.3（2026-11-11 已上线：迁移 037、重建前端并重载服务；观察中；tag `v3.3.0` 已打并推送）加一层账户维度：总仓位上限 60%、钱不够时拿一只持仓与候选比较（继续持有 / 半仓换 / 全仓换）、部分卖出与换仓复盘，工具面 38 个。v3.3.1（2026-11-12 已提交，补丁）修正拆股之后日线口径的读法：每日复查、周复盘、已结束计划的复盘与研究条件在比较前先把日线换到「当时的口径」（`investment_assistant/execution/basis.py`），无迁移，页面服务已在 2026-11-12 v3.4 阶段一上线时重载（含此修复）。v3.4（多市场：市场档案与 A 股，2026-11-12 起分两阶段实施，阶段一已上线）**已于 2026-11-19 撤销**：用户决定只做美股。v3.3.2（代码与测试已在 `main`；2026-11-19 已备份真实库、执行迁移 039、重建前端并重载页面服务、清理仓库之外的 A 股产物，观察中）把代码整体恢复到 v3.3.0 + v3.3.1 修复，新增迁移 039 删除 A 股那套表并撤销 038 给美股表加的东西；执行记录见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)。v3.5（关注名单与趋势体检，第一期；代码与测试在 `main`；2026-11-20 已备份、执行迁移 040、重建前端并重载页面服务，观察中，执行记录见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成)）把选股的方式换掉：不再从纳指 100 里筛、取前 5、占待入场名额、换仓比较、另开研究；用户自己维护关注名单（至多 30 只），系统每天对名单与持仓做体检（趋势状态、关键价位、五个信号、估值财报行业背景），买入计划只来自三个买入信号且要 agent 二次确认，持仓按三个目标位分批卖出、止损只上不下，信号出现后按第 5 / 10 / 20 个交易日的涨跌计分；工具面 31 个，页面加「关注」页。v3.6（回测；代码与测试已落地在 `main`，2026-11-20；同日在真实库执行迁移 041（先于备份，记录里写明）、取了回测日线、跑了回测并重载页面服务，上线第 1–5 步已执行、第 6 步观察中：下一次定时简报（2026-11-21 11:30）与对话工具经模型的核对还没做，发布没有宣布，记录见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察)）把三种买入信号在标普 500 与纳指 100 今日成分（515 只）2016 年以来的日线上逐日重放、走完假设计划，按信号类型 × 市场环境 × 行业汇总，作为参照展示在买入计划、简报、关注页、回测页与对话工具里；只展示、不拦截信号，回测的日线另存一张表、不碰每日采集；两条手动命令（`backtest-fetch`、`backtest-run`），工具面 32 个。

| 文档 | 内容 |
| --- | --- |
| [roadmap.md](roadmap.md) | v3 路线：一句目标、spec §15.6 第 0–5 步与状态，之后的第 6–11 步（v3.2 至 v3.6）；直接修改维护 |
| [specs/2026-11-05-agent-first-rebuild-design.md](specs/2026-11-05-agent-first-rebuild-design.md) | v3 设计：agent 入口与每日简报、规则草稿、MCP 工具面、页面服务与对话、保留与删除 |
| [plans/2026-11-05-v3-facts-and-tools.md](plans/2026-11-05-v3-facts-and-tools.md) | v3 第一阶段实施 plan：文档归档、Pi 无人值守可行性验证、事实层与工具面 |
| [specs/2026-11-06-v2-removal-design.md](specs/2026-11-06-v2-removal-design.md)、[plans/2026-11-06-v2-removal.md](plans/2026-11-06-v2-removal.md) | 提前移除 v2（v3 第 5 步）的设计与实施 plan：保留什么、删什么、迁移 033、与 v3 设计的出入 |
| [specs/2026-11-06-v3.1-plan-line-account-and-web-design.md](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md)、[plans/2026-11-07-v3.1-plan-line-account-and-web.md](plans/2026-11-07-v3.1-plan-line-account-and-web.md) | v3.1（已上线，定时验收待观察）：每日简报、计划线、止损纪律、账户、页面与对话的设计与实施 plan（迁移 034） |
| [specs/2026-11-08-v3.2-retrospect-research-and-page-polish-design.md](specs/2026-11-08-v3.2-retrospect-research-and-page-polish-design.md)、[plans/2026-11-08-v3.2-retrospect-research-and-page-polish.md](plans/2026-11-08-v3.2-retrospect-research-and-page-polish.md) | v3.2（已迁移与重载，待观察真实运行）：检验与复盘（执行复盘、规则检验、假设结果、周报）、研究与跟踪、页面的时间控件与金额的设计与实施 plan（迁移 035） |
| [specs/2026-11-09-v3.2.1-workbench-shell-and-data-views-design.md](specs/2026-11-09-v3.2.1-workbench-shell-and-data-views-design.md) | v3.2.1 设计：三栏工作台、纸面视觉、35 个工具的数据快照、七视图与三面板、迁移 036 与分步上线 |
| [plans/2026-11-09-v3.2.1-workbench-shell-and-data-views.md](plans/2026-11-09-v3.2.1-workbench-shell-and-data-views.md) | v3.2.1 实施 plan：存储、运行时、读接口、壳、数据视图、对话与收尾；2026-11-09 已发布 |
| [specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md](specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md) | v3.2.2 设计：今日与账户页卡片化、工具面板与上线验收 |
| [plans/2026-11-10-v3.2.2-page-cards-and-tool-list.md](plans/2026-11-10-v3.2.2-page-cards-and-tool-list.md) | v3.2.2 实施 plan：简报接口、今日与账户页、工具面板及收尾；2026-11-10 已发布 |
| [specs/2026-11-11-v3.3-account-cap-and-rotation-design.md](specs/2026-11-11-v3.3-account-cap-and-rotation-design.md) | v3.3 设计：总仓位上限 60%、钱不够才比较、换仓三选一与三道闸、部分卖出、换仓记录与复盘、迁移 037 与上线五步 |
| [plans/2026-11-11-v3.3-account-cap-and-rotation.md](plans/2026-11-11-v3.3-account-cap-and-rotation.md) | v3.3 实施 plan：迁移与仓储、纯函数层、编排与 API、前端与收尾；代码与测试已落地，2026-11-11 已上线 |
| [specs/2026-11-12-v3.4-multi-market-a-share-design.md](specs/2026-11-12-v3.4-multi-market-a-share-design.md) | v3.4 设计（2026-11-12 用户批准；**已撤销**，2026-11-19 由 v3.3.2 移除，保留为历史）：市场档案、每个市场一套同构的表、A 股的数据来源与交易制度差异（T+1、条件单、涨跌停、每手 100 股）、人民币钱袋、「明天开盘前」、市场开关与上线七步 |
| [plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md](plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md) | v3.4 阶段一实施 plan（**已撤销**，保留为历史）：美股金样、市场档案、按市场分套的表与命令行入口、页面接口按请求定市场、前端市场开关与收尾 |
| [plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md](plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md) | v3.4 阶段二实施 plan（**已撤销**，文件保留在 `plans/`）：A 股的数据来源与日线口径、交易制度差异、人民币钱袋、A 股每日任务与「明天开盘前」、迁移 038 |
| [specs/2026-11-19-v3.5-watchlist-checkup-design.md](specs/2026-11-19-v3.5-watchlist-checkup-design.md) | v3.5 设计：关注名单、每日体检（趋势状态与关键价位、五个信号、背景）、买入计划只来自买入信号、持仓三个目标位与止损、信号计分、页面与工具、迁移 040 与上线；§7 是起草时替用户做的 16 条决定 |
| [plans/2026-11-19-v3.5-watchlist-checkup.md](plans/2026-11-19-v3.5-watchlist-checkup.md) | v3.5 实施 plan：迁移与仓储、纯函数层、编排与 API、前端、收尾；代码与测试已落地，上线五步未执行 |
| [specs/2026-11-20-v3.6-backtest-design.md](specs/2026-11-20-v3.6-backtest-design.md) | v3.6 设计（2026-11-20 用户批准，代码与测试已落地；上线第 1–5 步已于 2026-11-20 执行，观察中）：三种买入信号的历史重放、假设计划与推演、对照组、按信号类型 × 市场环境 × 行业的汇总与回退、展示的四处、迁移 041 与上线；§7 是起草时替用户做的 19 条决定 |
| [plans/2026-11-20-v3.6-backtest.md](plans/2026-11-20-v3.6-backtest.md) | v3.6 实施 plan：纯函数层、迁移与仓储、补数据与运行、读侧与接口、前端、收尾；代码与测试已落地，上线第 1–5 步已于 2026-11-20 执行 |
| [specs/2026-11-19-a-share-removal-design.md](specs/2026-11-19-a-share-removal-design.md) | v3.3.2 设计：A 股与市场档案移除——整体恢复到 v3.3.0 + v3.3.1 修复、保留的文件、迁移 039 与保护、上线五步 |
| [plans/2026-11-19-a-share-removal.md](plans/2026-11-19-a-share-removal.md) | v3.3.2 实施 plan：恢复代码树、迁移 039 与测试、文档、收尾；代码与测试已落地，上线五步未执行 |
| [specs/2026-12-05-go-react-migration-design.md](specs/2026-12-05-go-react-migration-design.md) | v4 迁移设计：后端迁到 Go（gin + gorm、go-yfinance）、前端迁到 React + TypeScript，`backend/` 与 `frontend/`、新旧并存与反向代理、金样 / 接口快照 / 工具定义 / 影子运行等对齐手段、七期分期与各期验收；§9 是起草时替用户做的 10 条决定、§11 是按领域拆服务的修订；第 0 期代码与测试已落地（2026-12-06），go-yfinance 闸门通过（复权收盘价按容差 5e-6 比较）|
| [plans/2026-12-05-go-react-migration.md](plans/2026-12-05-go-react-migration.md) | v4 第 0 期实施 plan：后端配置与迁移、HTTP 服务与分层守护、前端地基、契约导出、go-yfinance 对照、收尾（末尾有按服务拆分的修订）；已实施（2026-12-06，尚未合并回 `main`），对照闸门通过（复权收盘价按容差 5e-6 比较），见 [对照记录](operations/go-yfinance-parity.md) |
| [operations/](operations/) | 运维文档：本机服务（外壳与页面接口）、每日任务、迁移与备份、v3 事实任务与工具面、Pi 无人值守 |
| [design-system.md](design-system.md) | 设计标准：原则、令牌（浅 / 深取值）、布局、状态词汇与语气、数据块五态、组件清单与 API、交互、图标与图表、文案；组件画廊在 `npm run dev` → `#_ui`（v3 保留的组件层仍以它为标准，spec §15.1） |
| [getting-started.md](getting-started.md) | v3 的上手指南：安装、配置（`.env` 与配置文件）、建库、运行（`facts`、`toolsurface`、`daily`、外壳服务与页面）、三套测试 |
| [knowledge/concepts/](knowledge/concepts/) | 概念卡：指标（`indicator.`）、规则（`rule.`）、计划（`plan.`）三组共 40 张（指标 15、规则 8、计划 17，v3.6 新增 `plan.backtest`），`toolsurface` 的概念卡工具读它们 |

### v2（已归档）

v2 的路线、功能、架构、概念卡与运维文档已移入 [archive/v2/](archive/v2/)，只读：

| 位置 | 内容 |
| --- | --- |
| [architecture.md](archive/v2/architecture.md) | v2 的运行形态、代码分层、主线数据流、数据表分组、定时任务与前端 |
| [features/](archive/v2/features/) | v2 的各功能文档：每日工作流、Agent 轨道、账本与模拟交易、复盘、观察池与市场环境、数据菜单、数据注册表、研究、组合经理、系统内 roadmap、功能开关、知识层、SEC 下载与监控、基本面、v1 墓碑页 |
| [roadmap/](archive/v2/roadmap/roadmap.md) | v2 的路线与决策 #1–#124；同目录 `v2.x-acceptance.md` 保存各版真实验收证据 |
| [knowledge/](archive/v2/knowledge/) | v2 的 89 张概念卡（系统、复盘、Agent、数据族、账户五组）与原理页 `principles.md` |
| [operations/](archive/v2/operations/scheduling-and-notifications.md) | v2 的调度线程、任务注册表、运行报告与通知配置 |

### 运维（operations/）

| 文档 | 内容 |
| --- | --- |
| [local-service.md](operations/local-service.md) | 外壳服务：当前状态（v3.5 已于 2026-11-20 上线；v3.6 同日重载上线，观察中）、LaunchAgent、启动链路、页面接口清单（含 v3.5 的关注名单接口与 v3.6 的三个回测接口）、v3.5 上线五步（步骤全文；v3.5 已于 2026-11-20 上线）、v3.3 上线五步（第 1–4 步已执行）、重新加载与卸载、日志与路径、认证 |
| [daily-run.md](operations/daily-run.md) | 每日任务（v3.1；v3.2 增周报；v3.5 起按关注名单的体检与信号）：五件事、体检、信号与计划（买入计划只来自买入信号、持仓目标位与止损、信号计分）、命令行与退出码、LaunchAgent 安装、重跑与补查、简报与草稿位置、Discord、周报、预算与重试、故障排查、验收对照（A1–A22、B1–B19 与 Review Focus） |
| [migrations-and-backup.md](operations/migrations-and-backup.md) | 迁移清单 001–041、真实库备份与执行（含 033 的执行记录、034 的步骤与记录、035 的执行记录、036 的执行记录、037 与 v3.3 上线五步的步骤与执行记录、039 与 v3.3.2 上线五步的执行记录、040 与 v3.5 上线步骤的执行记录与对真实库现状的核对、041 与 v3.6 上线六步的步骤与第 1–5 步的执行记录，第 6 步待观察）、一次性测试库 |
| [go-yfinance-parity.md](operations/go-yfinance-parity.md) | v4 第 0 期闸门：go-yfinance 与现有 yfinance 链路的对照（2026-12-06）：结论为通过（复权收盘价 Yahoo 自身抖动，按相对容差 5e-6 比较，其余逐位相等）、抖动证据、裁决、重跑命令、结果与逐位相等口径下的差异清单 |
| [go-shadow-run.md](operations/go-shadow-run.md) | v4 第 3 期影子运行：同一份 dump 上 Python 与 Go 各跑事实任务与回测再比对；用法、报告读法、抹平规则、合并后用真实库 dump 连续 5 个交易日的做法、本期结果 |
| [backtest.md](operations/backtest.md) | 回测（v3.6）：两条命令（`backtest-fetch`、`backtest-run`）与退出码、补数据的耗时与中断后接着跑、股票池、运行报告怎么看、什么时候要重跑、回测不含什么、排查、第一次真实运行（2026-11-20）与已知限制；已上线（2026-11-20），观察中 |
| [go-agent.md](operations/go-agent.md) | v4 第 4 期 Go `agent`：运行与端口、`pi.lock` 与运行时目录、Pi 目录与二进制、`agent mcp`、简报会话、真实 Pi 冒烟脚本（先征得同意）、第 5 期切换要改的地方 |
| [go-daily.md](operations/go-daily.md) | v4 第 5 期 Go 版每日任务：`ia daily run` 与 `scheduler`、锁与 lease、开跑前检查、失败时的行为、推送、命令行、与 Python 版互斥、整个任务的影子运行 |
| [go-cutover.md](operations/go-cutover.md) | v4 从 Python 版切换到 Go 版的手册：八个步骤（各带前置条件、命令、核对项、回滚、是否需授权）、整体回滚、观察期；尚未执行 |
| [pi-unattended.md](operations/pi-unattended.md) | Pi 无人值守运行可行性（v3 第 0 步）：专用配置目录、实测命令行、事件与成败判定、十项检查结果 |
| [v3-facts.md](operations/v3-facts.md) | v3 事实任务与工具面（v3 第 1 步）：命令与退出码、草稿位置、`v3` 配置键、工具面（v3.6 起 32 个，含 `get_backtest_reference`；v3.2 至 v3.3 的研究、换仓等 38 个工具的说明为历史）、v3.6 的回测命令与 `backtest` 配置键、并行期共用事实表、迁移 032 与真实库试跑记录 |
| [../scripts/README.md](../scripts/README.md) | 脚本：`scripts/start_local.py`（本机服务入口）与 `scripts/pi_precheck/`（v3 第 0 步的 Pi 无人值守核查） |

## 方向与历史

| 位置 | 内容 |
| --- | --- |
| [roadmap.md](roadmap.md) | v3 路线（直接修改维护）：目标、spec §15.6 第 0–5 步与状态 |
| [specs/](specs/) | 各阶段的设计 spec（v3：[2026-11-05 agent 优先重做](specs/2026-11-05-agent-first-rebuild-design.md)） |
| [plans/](plans/) | 各阶段的实施 plan（v3 第一阶段：[2026-11-05 facts and tools](plans/2026-11-05-v3-facts-and-tools.md)） |
| [archive/v2/](archive/v2/) | **v2（已归档）**：路线与验收记录（[roadmap/](archive/v2/roadmap/roadmap.md)）、功能文档（[features/](archive/v2/features/)）、[architecture.md](archive/v2/architecture.md)、概念卡与原理页（[knowledge/](archive/v2/knowledge/)）、运维文档（[operations/](archive/v2/operations/scheduling-and-notifications.md)） |
| [archive/v2/roadmap/v2.8-runtime-feasibility.md](archive/v2/roadmap/v2.8-runtime-feasibility.md) | 本地 CLI 运行时可行性报告（2026-10-28）：`claude-code`、`codex`、`pi` 在无人值守、禁用自带工具、接本地 MCP、token 用量、批处理时限五项上的实测。同日被 v2 roadmap 决策 #63 取代（v2.8 不再做运行时切换），保留为历史依据 |
| [archive/roadmap-v1/](archive/roadmap-v1/README.md) | roadmap v1 及其 spec、plan、评审 |
| [../CHANGELOG.md](../CHANGELOG.md) | 按版本记录的变更 |

## 维护规则

| 类别 | 回答的问题 | 什么时候改 |
| --- | --- | --- |
| roadmap | 往哪走、为什么、走到哪一步了 | 仓库文件 `docs/roadmap.md`，直接修改 |
| spec | 某个阶段为什么这样设计 | 写成后冻结，只增不改；命名 `specs/YYYY-MM-DD-<topic>-design.md` |
| plan | 某个阶段怎么实施 | 写成后冻结，只增不改；命名 `plans/YYYY-MM-DD-<topic>.md` |
| operations | 系统怎么跑、怎么备份与恢复 | 和代码在同一个提交里更新 |
| 设计标准（design-system） | 前端用什么令牌、组件、状态词汇和交互规则 | 组件、令牌或交互规则变了，与代码同一个提交更新 `design-system.md` |
| knowledge（概念卡与原理） | 系统里每个概念是什么意思、系统怎么跑 | 与改口径的代码同一个提交更新；口径变了该卡 `version` 加 1（改措辞、补例子不加） |

冻结文档只修失效链接，不改正文。`tests/test_docs_links.py` 会检查所有相对链接都指向存在的文件。
