# 文档索引

建议按这个顺序读：[roadmap.md](roadmap.md) 看 v3 走到哪一步；v3 的设计见 [specs/](specs/)、实施 plan 见 [plans/](plans/)；怎么在本机跑起来见 [getting-started.md](getting-started.md)。

## 系统现在是什么样

v4（迁移到 Go + React）第 0 期至第 6 期已全部完成、合并入 `main` 并于 **2026-12-12 正式上线生产**：生产运行在 Google Cloud VM（原生 Linux amd64 二进制 + **PM2** 托管 6 个 Go 常驻服务 + `ia-gateway` 直接托管 `frontend/dist` + 宿主机系统级 `systemd` 每日定时器），经 Tailscale 内网由 `personal-vps` Nginx 提供公网 HTTPS 与无缓冲 SSE 反代，不存放源码、不使用 Docker。代码在 `backend/`（Go 服务与 `ia` 命令）、`frontend/`（React）、`deploy/`（生产 PM2 模板见 [deploy/pm2/README.md](../deploy/pm2/README.md)，本机 LaunchAgent / systemd / Docker 模板见 [deploy/README.md](../deploy/README.md)），日常发版由项目内 skill `.agents/skills/push-ia-prod/SKILL.md` 驱动；冻结的测试夹具在 `backend/testdata/`，迁移文件在 `backend/migrations/`。Go 版对话的运行见 [go-agent](operations/go-agent.md)，每日任务见 [go-daily](operations/go-daily.md)，切换手册与生产上线说明见 [go-cutover](operations/go-cutover.md)；历史 Python 代码仅存于历史提交 `68e8a440`。

v3 的各期（v3.0 至 v3.6：事实层与工具面、每日简报与计划线、复盘与研究、三栏工作台、仓位上限与换仓、A 股的加入与撤销、关注名单与趋势体检、回测）按版本记在 [roadmap.md](roadmap.md) 与 [CHANGELOG](../CHANGELOG.md)；每一期的设计在 [specs/](specs/)、实施 plan 在 [plans/](plans/)，各次上线的执行记录在 [archive/v3/operations/](archive/v3/operations/)。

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
| [operations/](operations/) | 运维文档（Go 版）：每日任务、迁移与备份、事实任务与工具面、回测、Go 服务的运行与切换；只讲 Python 版的运维文档在 [archive/v3/operations/](archive/v3/operations/) |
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
| [daily-run.md](operations/daily-run.md) | 每日任务的业务说明与运维：五件事、体检、信号与计划（买入计划只来自买入信号、持仓目标位与止损、信号计分）、命令行（`ia daily run|settings`）与退出码、定时安装、重跑与补查、简报与草稿位置、Discord、周报、预算与重试、故障排查 |
| [migrations-and-backup.md](operations/migrations-and-backup.md) | 迁移清单 001–041（文件在 `backend/migrations/`）、`ia migrate` 的用法与「未备份」拒绝、`pg_dump` 备份与恢复、一次性测试库的起法；历次真实库执行记录在[归档](archive/v3/operations/migrations-and-backup.md) |
| [go-yfinance-parity.md](operations/go-yfinance-parity.md) | v4 第 0 期闸门：go-yfinance 与现有 yfinance 链路的对照（2026-12-06）：结论为通过（复权收盘价 Yahoo 自身抖动，按相对容差 5e-6 比较，其余逐位相等）、抖动证据、裁决、重跑命令（已随 Python 删除，保留作记录）、结果与逐位相等口径下的差异清单 |
| [go-shadow-run.md](operations/go-shadow-run.md) | v4 第 3 期影子运行：同一份 dump 上 Python 与 Go 各跑事实任务与回测再比对；用法、报告读法、抹平规则、合并后用真实库 dump 连续 5 个交易日的做法、本期结果 |
| [backtest.md](operations/backtest.md) | 回测（v3.6）：两条命令（`ia facts backtest-fetch`、`backtest-run`）与退出码、补数据的耗时与中断后接着跑、股票池、运行报告怎么看、什么时候要重跑、回测不含什么、排查、第一次真实运行与已知限制 |
| [go-agent.md](operations/go-agent.md) | Go `agent`：生产 PM2 与宿主机 Pi 运行、端口、`pi.lock` 与运行时目录、Pi 包装脚本、`agent mcp`、简报会话与真实 Pi 冒烟脚本 |
| [go-daily.md](operations/go-daily.md) | Go 版每日任务：`ia daily run` 与 `scheduler`、PM2 / systemd 保活、锁与 lease、开跑前检查、失败时的行为、推送、命令行与影子运行 |
| [go-cutover.md](operations/go-cutover.md) | v4 上线状态（2026-12-12 已于 GCP VM + PM2 上线）与原 macOS 切换/回滚手册参考 |
| [v3-facts.md](operations/v3-facts.md) | 事实任务与工具面：`ia facts run|show` 与退出码、草稿位置、`v3` 与 `backtest` 配置键、工具面（`agent mcp`，32 个工具）；试跑与冒烟记录在[归档](archive/v3/operations/v3-facts.md) |

### v3 运维文档（已归档）

只讲 Python 版的运维文档已挪进 [archive/v3/operations/](archive/v3/operations/)（文件头注明归档日期与对应的 Go 版文档），只读：

| 文档 | 内容 |
| --- | --- |
| [local-service.md](archive/v3/operations/local-service.md) | Python 外壳服务：启动链路（`start.command`）、页面接口清单、各版上线步骤与执行记录、重新加载与卸载；Go 版的服务与接口见 [backend/README](../backend/README.md) |
| [pi-unattended.md](archive/v3/operations/pi-unattended.md) | Pi 无人值守运行可行性（v3 第 0 步）：专用配置目录、实测命令行、事件与成败判定、十项检查结果 |
| [daily-run.md](archive/v3/operations/daily-run.md)、[migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md)、[v3-facts.md](archive/v3/operations/v3-facts.md)、[backtest.md](archive/v3/operations/backtest.md) | 这四份的 Python 版原文：命令是 Python 的，另含 v3.1 / v3.2 的验收对照表、历次真实库迁移的执行记录、试跑与冒烟记录；Go 版在 [operations/](operations/) 同名文件 |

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

冻结文档只修失效链接，不改正文。`backend/scripts/docslinks_test.go`（随 `go test ./...` 运行）会检查 `README.md`、`docs/`（`specs/`、`plans/`、`team/`、`archive/` 除外）、`backend/`、`frontend/`、`deploy/` 下 Markdown 里的相对链接都指向存在的文件。只讲已删除系统的运维文档不留在 `operations/`：归档到 `archive/v<版本>/operations/`，文件头注明归档日期与原因，索引同步。
