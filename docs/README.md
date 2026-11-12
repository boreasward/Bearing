# 文档索引

建议按这个顺序读：[roadmap.md](roadmap.md) 看 v3 走到哪一步；v3 的设计见 [specs/](specs/)、实施 plan 见 [plans/](plans/)；怎么在本机跑起来见 [getting-started.md](getting-started.md)。

## 系统现在是什么样

v3 重做进行中。旧系统（v2）已在 2026-11-06 移除，仓库里是 v3 的事实层与工具面、数据层与推导层、前端组件层和一个服务外壳；v3.1（已上线，定时验收待观察）在外壳上加了页面与对话，并新增计划线、止损纪律、账户与每日简报；v3.2（2026-11-09 已迁移并重载页面服务，待观察真实运行）在 v3.1 之上加检验与复盘、研究与跟踪、页面的时间控件与金额。v3.2.1（2026-11-09 已发布：迁移 036、重建前端并重载服务、真实 Pi 冒烟通过）把页面换成对话居中的三栏工作台，并给 35 个工具加数据快照卡。v3.2.2（2026-11-10 已发布：重建前端并重载服务、真实页面核对）把「今日」「账户」拆成卡片，并在抽屉里加只读的工具面板。v3.3（2026-11-11 已上线：迁移 037、重建前端并重载服务；观察中；tag `v3.3.0` 已打并推送）加一层账户维度：总仓位上限 60%、钱不够时拿一只持仓与候选比较（继续持有 / 半仓换 / 全仓换）、部分卖出与换仓复盘，工具面 38 个。v3.3.1（2026-11-12 已提交，补丁）修正拆股之后日线口径的读法：每日复查、周复盘、已结束计划的复盘与研究条件在比较前先把日线换到「当时的口径」（`investment_assistant/execution/basis.py`），无迁移，页面服务待重载。v3.4（2026-11-12，未打 tag；阶段一已上线并核对，阶段二代码与测试已落地、待上线）把「因市场而异」的东西收进市场档案（`investment_assistant/core/market.py`，`us` 与 `cn`）：A 股一套同构的表建在 schema `cn`（由现有迁移 001–037 建出，阶段一没有新迁移），连接、advisory lock、简报与工作目录、命令行（`--market`）与页面接口（请求头 `X-Market`、`GET /api/markets`、503 `market_not_ready`）都按市场分开，`pi.lock` 仍是全机一把；页面顶栏加市场开关（A 股红涨绿跌、`¥`、北京时间、链接 `#cn/...`）。美股行为不变，由金样测试 `tests/test_us_golden.py` 守护。阶段二（代码与测试已落地，待上线 R0–R6，需用户逐步授权）在 A 股那套表上做完整的每日流程：数据来源与日线口径（腾讯、baostock、中证指数公司、东方财富、巨潮，主备源，见 [operations/cn-data-sources.md](operations/cn-data-sources.md)）、沪深 300 主板股票池与偏科技成长的排序、T+1 / 涨跌停 / 每手 100 股 / 条件单等交易制度差异、停牌、人民币钱袋、A 股每日任务（周一至周五 19:00）与简报的「明天开盘前」、迁移 038（对两套表都执行）、前端的中文简称。

| 文档 | 内容 |
| --- | --- |
| [roadmap.md](roadmap.md) | v3 路线：一句目标、spec §15.6 第 0–5 步与之后新增的第 6–8 步与状态；直接修改维护 |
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
| [specs/2026-11-12-v3.4-multi-market-a-share-design.md](specs/2026-11-12-v3.4-multi-market-a-share-design.md) | v3.4 设计（2026-11-12 用户批准；阶段一已上线并核对，阶段二代码与测试已落地、待上线）：市场档案、每个市场一套同构的表、A 股的数据来源与交易制度差异（T+1、条件单、涨跌停、每手 100 股）、人民币钱袋、「明天开盘前」、市场开关与上线七步 |
| [plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md](plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md) | v3.4 阶段一实施 plan（已上线并核对）：美股金样、市场档案、按市场分套的表与命令行入口、页面接口按请求定市场、前端市场开关与收尾；阶段二的 plan 见下一行 |
| [plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md](plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md) | v3.4 阶段二实施 plan（代码与测试已落地，待上线）：A 股的数据来源与日线口径（腾讯、baostock、东方财富、巨潮）、沪深 300 主板股票池与偏科技成长排序、每手 100 股 / 涨跌停 / T+1 / 条件单、停牌、人民币钱袋、每日任务与「明天开盘前」简报、迁移 038、前端简称与缓存、上线步骤 R0–R6 |
| [operations/](operations/) | 运维文档：本机服务（外壳与页面接口）、每日任务、迁移与备份、v3 事实任务与工具面、Pi 无人值守 |
| [design-system.md](design-system.md) | 设计标准：原则、令牌（浅 / 深取值，含 A 股红涨绿跌的 `data-up`）、布局、状态词汇与语气、数据块五态、组件清单与 API（含市场开关、币种与时区的来源、A 股的「明天开盘前」卡与中文简称）、交互、图标与图表、文案；组件画廊在 `npm run dev` → `#_ui`（v3 保留的组件层仍以它为标准，spec §15.1） |
| [getting-started.md](getting-started.md) | v3 的上手指南：安装、配置（`.env` 与配置文件，含 `markets` 一节）、建库（含 `migrate --market cn` 与 `--status`、迁移 038）、运行（`facts`、`toolsurface`、`daily`、外壳服务与页面，命令带 `--market`，A 股的命令）、三套测试与联网探活 |
| [knowledge/concepts/](knowledge/concepts/) | 概念卡：指标（`indicator.`）、规则（`rule.`）、计划（`plan.`）三组共 43 张，`toolsurface` 的概念卡工具读它们 |
| [knowledge/cn-notes/](knowledge/cn-notes/) | v3.4 阶段二：14 张按美股措辞写成的概念卡的 A 股读法（每张一个 `<卡 id>.md`，纯文字），`get_concept` 在 A 股下作为 `market_note` 一并返回；原卡不动、版本号不变，不进卡片目录与页面 |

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
| [local-service.md](operations/local-service.md) | 外壳服务：当前状态（v3.3 已上线，观察中；v3.4 阶段一已上线并核对，阶段二待上线）、LaunchAgent、启动链路、页面接口清单（含 `X-Market`、`GET /api/markets`、503 `market_not_ready`、`GET /api/names`、`/api/today` 的 `tomorrow`）、v3.4 阶段一上线步骤与执行记录（先重载后端再重建前端）、v3.4 阶段二上线步骤 R0–R6（需用户逐步授权，未执行；R2 装依赖、先后端后前端、停下来等美股定时简报照常）、v3.3 上线五步（第 1–4 步已执行）、重新加载与卸载、日志与路径、认证 |
| [daily-run.md](operations/daily-run.md) | 每日任务（v3.1；v3.2 增研究复查与周报；v3.3 增换仓比较；v3.4 增 `--market` 与 A 股每日任务）：五件事、命令行与退出码、按市场运行（`briefs/cn`、工作目录、`pi.lock` 仍一把）、A 股每日任务（周一至周五 19:00、「明天开盘前」、错误日的两种新原因、推送频道、LaunchAgent 模板、R3–R6）、LaunchAgent 安装、重跑与补查、简报与草稿位置、Discord、周报、预算与重试、故障排查、验收对照（A1–A22、B1–B19 与 Review Focus） |
| [migrations-and-backup.md](operations/migrations-and-backup.md) | 迁移清单 001–038、真实库备份与执行（含 033 的执行记录、034 的步骤与记录、035 的执行记录、036 的执行记录、037 与 v3.3 上线五步的步骤与执行记录）、v3.4 阶段一的两套表与各自的迁移台账、`migrate --market` 与 `--status`、整库备份与恢复单个市场、上线第 1–2 步（已执行）、038 与阶段二上线 R0–R1（需用户授权，未执行）、一次性测试库 |
| [cn-data-sources.md](operations/cn-data-sources.md) | A 股数据来源（v3.4 阶段二）：每类数据的主备源、价格口径与保护、已知限制、探活命令、每年更新休市表的步骤、申万对照表与股票池快照 / 简称文件的位置与重建、上线第 3 步（R3）的厂商字段核对清单 |
| [pi-unattended.md](operations/pi-unattended.md) | Pi 无人值守运行可行性（v3 第 0 步）：专用配置目录、实测命令行、事件与成败判定、十项检查结果 |
| [v3-facts.md](operations/v3-facts.md) | v3 事实任务与工具面（v3 第 1 步）：命令与退出码（含 `--market`）、草稿位置（A 股在 `briefs/cn/`）、`v3` 配置键、工具面 38 个（v3.2 加研究与复盘相关变化，v3.3 加换仓三个工具与四个配置键，v3.4 阶段二的 A 股工具说明与 agent 补充）、A 股的事实任务与配置键、并行期共用事实表、迁移 032 与真实库试跑记录 |
| [../scripts/README.md](../scripts/README.md) | 脚本：`scripts/start_local.py`（本机服务入口）、`scripts/pi_precheck/`（v3 第 0 步的 Pi 无人值守核查）与 `scripts/launchd/`（美股与 A 股每日任务的 LaunchAgent 模板） |

## 方向与历史

| 位置 | 内容 |
| --- | --- |
| [roadmap.md](roadmap.md) | v3 路线（直接修改维护）：目标、spec §15.6 第 0–5 步与之后新增的第 6–8 步与状态 |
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
