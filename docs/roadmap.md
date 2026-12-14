# Roadmap（v3）

v3 重做的目标（spec §2 目标 1–3）：入口是 agent——每天一份简报回答「最近行情适合交易什么」，落到个股；先出草稿（规则算出的个股名单，不调模型，事实任务一结束就存在），再自动取前 5 只做二次确认并输出交易计划，之后可以在同一个工作区对话追问。

2026-11-19 起（v3.5）简报不再从纳指 100 里筛个股：每天对用户的关注名单（至多 30 只）与持仓做体检，只有当天出现回调结束、整理突破、超跌企稳三种买入信号之一、且 agent 二次确认没有反证的股票才出买入计划，持仓按三个目标位分批卖出、最后一部分跟着趋势走；上一段说的「前 5 只二次确认」是 v3.1 至 v3.3 的做法，已被取代。

| 步 | 内容 | 版本 | 状态 |
| --- | --- | --- | --- |
| 0 | Pi 可行性验证 | v3.0.0 | 已完成（2026-11-05 十项检查 10/10 通过，见 [operations/pi-unattended.md](archive/v3/operations/pi-unattended.md)） |
| 1 | 事实层与工具面 | v3.0.0 | 已完成（迁移 032 已在真实库执行；2026-11-06 真实库成功路径试跑与真实 Pi 冒烟通过，见 [operations/v3-facts.md](operations/v3-facts.md)） |
| 5 | 旧系统下线（提前） | v3.0.0 | 已完成（2026-11-06）：后端、前端、概念卡与文档移除或归档；迁移 033 已在真实库执行；旧服务已 `bootout`（见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md)、[operations/local-service.md](archive/v3/operations/local-service.md)） |
| 2 | 每日简报 | v3.1.0 | 代码与测试已落地（`daily run` 五件事、错误日 / 重跑 / 补查、Discord 推送、LaunchAgent 模板）；**待上线**（装 LaunchAgent、连续 3 个定时交易日无人工干预，spec §15），见 [operations/daily-run.md](operations/daily-run.md) |
| 3 | 页面服务与对话 | v3.1.0 | 代码与测试已落地（外壳上的四块页面 + 设置面板、`/api/...` 接口、SSE 对话、运行时锁与设置）；**待上线**（重新加载页面服务），见 [operations/local-service.md](archive/v3/operations/local-service.md) |
| 4 | 概念学习 | — | 未开始 |
| 6 | 检验与复盘（v3.1 之外新增）：已结束计划的结果与按规则 / 形态 / 行业分组的胜率与盈亏比、未执行计划的假设结果、周报 | v3.2.0 | 代码与测试已落地（检验与复盘、研究与跟踪、页面的时间控件与金额）；2026-11-09 经用户授权上线前两步（备份与迁移 035、重建前端并重载页面服务，spec §13 第 1、2 步）；**待观察**（下一个定时交易日的研究复查与周五周报、对话里发起一份真实研究走一轮，spec §13 第 3、4 步，通过后发布 v3.2.0），v3.2.1 工作台壳与数据视图 2026-11-09 已发布（迁移 036、重建前端并重载服务、真实 Pi 冒烟通过），v3.2.2 页面卡片化与工具面板 2026-11-10 已发布（重建前端并重载服务、真实页面核对），见下方链接 |
| 7 | 账户维度：仓位上限与换仓比较（v3.1 / v3.2 之上新增）：总仓位上限 60%、钱不够时拿一只持仓与候选比较（继续持有 / 半仓换 / 全仓换，三道闸）、部分卖出、换仓复盘 | v3.3.0 | 代码与测试已落地（迁移 037、工具面 38 个、换仓记录与复盘、页面五处）；**2026-11-11 已上线**（spec §14 第 1–4 步：备份、迁移 037、重载页面服务、核对账户页）；**观察中**（第 5 步：第一次真实换仓比较，或连续 5 个定时交易日没有触发而简报正常）；tag `v3.3.0` 已打并 push（2026-11-12），见 [operations/migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#037-与-v33-上线五步第-1-4-步已执行第-5-步观察中)、[operations/local-service.md](archive/v3/operations/local-service.md#v33-上线五步第-1-4-步已执行第-5-步观察中) |
| 8 | 多市场：市场档案与 A 股（v3.4）：每个市场一份档案（币种、时区、日历、基准、涨跌色等）、每个市场一套同构的表（A 股在 schema `cn`）、命令行与页面接口按市场分开、页面市场开关；阶段二：A 股的数据来源与日线口径（腾讯、baostock、东方财富、巨潮等，主备源）、沪深 300 主板股票池与偏科技成长排序、T+1 / 涨跌停 / 每手 100 股 / 条件单、停牌、人民币钱袋、A 股每日任务（周一至周五 19:00）与简报的「明天开盘前」、迁移 038 | v3.4.0 | **已撤销（2026-11-19）**：A 股使用频率低，用户决定只做美股，市场档案一并拆掉，见第 9 步。该行最后一次更新的状态（原文保留备查，部分已过时：其后迁移 038 与阶段二上线步骤 R0–R3 已于 2026-11-12 至 11-13 执行，见 CHANGELOG 3.4.0 条目的「阶段二上线记录」）：**阶段一已上线并核对（2026-11-12，spec §16 第 1–3 步已执行，美股当天定时简报与账户数字照常、与上线前一致）；阶段二代码与测试已落地，待上线（阶段二上线步骤 R0–R6，每一步需用户单独授权，一步都没有执行）。** 阶段二不动美股行为（金样 `tests/test_us_golden.py` 逐字节守护）；真实库没有迁移 038、没有装 A 股的定时任务、线上页面服务与 `web/dist` 还是阶段一的版本；A 股数据源的字段名与单位全部是按手写夹具假设的，要在 R3 对真实响应逐项核对。步骤见 operations/local-service.md（该节已随 A 股移除）、operations/migrations-and-backup.md（该节已随 A 股移除）、operations/daily-run.md（该节已随 A 股移除）、operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）；阶段一的上线记录见 operations/local-service.md（该节已随 A 股移除）、operations/migrations-and-backup.md（该节已随 A 股移除） |
| 9 | A 股与市场档案移除：代码回到 v3.3.0 + v3.3.1 修复，迁移 039 删除 A 股那套表并撤销 038 | v3.3.2 | 代码与测试已落地；**上线五步的前四步已执行（2026-11-19：整库备份、迁移 039、重建前端并重载页面服务、清理仓库之外的 A 股产物，核对通过），第 5 步观察中**，见 [spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)、[operations/migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中) |
| 10 | 关注名单与趋势体检（第一期）：用户的关注名单（至多 30 只，记行业与供应链位置）、每天对名单与持仓的体检（趋势状态、关键价位、五个信号、估值财报行业背景）、买入计划只来自三个买入信号、持仓三个目标位分批卖出（止损只上不下）、信号计分；去掉筛选、前 5、待入场名额与替换、换仓比较、研究与「持有满 N 天卖出」；迁移 040 | v3.5.0 | **代码与测试已落地（2026-11-19，`main`）；2026-11-20 已上线前三步**（备份、迁移 040、重建前端并重载页面服务，核对通过），第一次真实运行是当天 11:30 的定时任务，观察中；三套全量在收尾 Task 里跑，结果见 [CHANGELOG](../CHANGELOG.md) 的 3.5.0。见 [spec](specs/2026-11-19-v3.5-watchlist-checkup-design.md)、[plan](plans/2026-11-19-v3.5-watchlist-checkup.md)、[operations/migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成) |
| 11 | 回测：三种买入信号在标普 500 加纳指 100 今日成分（约 520 只）加关注名单上、2016 年以来的日线上重放，每个信号按每日流程同一套规则走完一份假设计划；设对照组（随机日买入、同样卖法）；按「信号类型 × 市场环境 × 行业」汇总、样本不足逐级回退；结果只展示（买入计划卡与简报的历史参照、关注页的单只历史、回测页、只读工具），不拦截信号；回测的日线另存一张表，不碰每日采集的日线；迁移 041 | v3.6.0 | **代码与测试已落地（2026-11-20，`main`）；上线第 1–5 步已于 2026-11-20 执行**（迁移 041、补回测日线、回测运行、重建前端并重载页面服务；第 6 步待做：观察下一次定时简报（2026-11-21 11:30）与模型提供方恢复后的对话工具核对，通过后再发布）；2026-11-21 的定时简报照常产出，每日数据没被回测改动、日志里没有回测相关的报错（第 3 步已核对）；当天模型提供方仍关着，简报的 agent 部分未完成，对话工具仍未经模型核对；三套全量与整个改动的终审在收尾 Task 里跑，结果见 [CHANGELOG](../CHANGELOG.md) 的 3.6.0。见 [spec](specs/2026-11-20-v3.6-backtest-design.md)、[plan](plans/2026-11-20-v3.6-backtest.md)、[operations/backtest.md](operations/backtest.md)、[operations/migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察) |
| 12 | 迁移到 Go + React（v4）：后端 Go（gin + gorm，按领域拆成多个服务，Yahoo 数据用 go-yfinance）、前端 React + TypeScript，前后端分离；新代码在 `backend/`、`frontend/`；渐进式，分七期（第 0 期地基与闸门 → 只读页面 → 写操作与账户 → 采集与事实任务 → 工具面、运行时与对话 → 每日任务与切换 → 下线 Python 与 Svelte），每期结束线上照常出简报 | v4.0.0 | **第 0 期代码与测试已落地（2026-12-06，分支 `team/20261206-0958-go-react-0`，尚未合并回 `main`）；go-yfinance 对照闸门通过**：Yahoo 的复权收盘价每次请求都在抖动（现有 Python 链路对自己同样对不上），用户 2026-12-07 裁决只有 `adj_close` 按相对容差 5e-6 比较、其余字段逐位相等；按此口径日线、财报日、资讯、异常、经代理访问都通过（见 [对照记录](operations/go-yfinance-parity.md)），第 3 期的采集可以开工。`ia migrate`、`gateway`、`marketdata` 骨架、React 空壳与契约快照已完成；代理结果只与临时起的 Python 页面服务比对过（当时线上 8787 没在运行）。线上仍是 Python 版。见 [spec](specs/2026-12-05-go-react-migration-design.md)、[plan](plans/2026-12-05-go-react-migration.md)。**第 1+2 期（只读页面、写操作与账户）与第 3 期（采集与事实任务）代码与测试已落地**，两条分支 2026-12-08 合并进 `go-react-migration`（尚未合并回 `main`、没有上线）：`portfolio` 与 `research` 两个 Go 服务接管页面的 GET 与 7 个写接口（简报、对话、设置仍转 Python），React 版做完全部页面（对话只读）；Go 版采集（`marketdata`）、事实任务与回测（`ia facts …`）、分析侧与执行侧金样；采集对照与影子运行在构造的输入上零差异（FRED 与 SEC 各来源没有凭据，只做了离线验证）。合并时两边各自写的重复纯函数还没换成归属包（见 `backend/OWNERSHIP.md` 的临时副本），排在第 4 期最先做。还差：用户在 8790 上做一次真实写操作核对；用真实库 dump 连续 5 个交易日影子运行（当时手册 `go-shadow-run.md` 已于上线后清理）。线上仍是 Python 版。**第 4 期（去重、工具面、运行时与对话）代码与测试已落地（2026-12-09，分支 `team/20261208-2258-go-react-4`，尚未合并回 `main`、没有上线）**：重复纯函数收归单一归属包并补审查遗留；新增 `agent` 服务（简报、对话、设置接口，`agent mcp` 工具面，Pi 与 `fake` 运行时，`agent brief run`），React 版对话可发可取消；对话与简报两条链路在 `fake` 运行时上与 Python 零差异。还差：经使用者同意后跑一次真实 Pi 冒烟（`backend/scripts/pi-smoke.sh`，见 [go-agent](operations/go-agent.md)）。线上仍是 Python 版。**第 5 期（每日任务、部署模板、影子运行与切换手册）代码与测试已落地（2026-12-09，分支 `team/20261209-0502-go-react-5`，尚未合并回 `main`、没有上线）**：修掉第 4 期审查遗留；`scheduler` 服务与 `ia daily`（事实任务、简报会话、终稿、Discord 推送、周报）；LaunchAgent、systemd、Docker 模板；每日任务影子对照在离线种子与一份真实库 dump 的三个交易日上零差异（指定的 2026-12-07 当天真实会话没做成、没有工具调用可重放；真实数据上没有重放到 `save_verdict`、`save_plan`）；切换手册在一次性库与临时端口上演练过（`launchctl`、真实库、真实 Pi 没有执行；Docker 与 systemd 模板没有在实机构建或校验）。见 [go-daily](operations/go-daily.md)（当时切换手册 `go-cutover.md` 已于上线后清理）。还差：按手册切换（每步需授权）、真实 Pi 冒烟、观察 3 个定时交易日、合并回 `main`。线上仍是 Python 版。**第 6 期（第 5 期审查遗留、删除 Python 与 Svelte、迁移文件与测试夹具搬进 `backend/`、带 `--legacy-root` 的影子工具、改写并演练过的切换手册、文档换成 Go / React）代码与测试已落地并合入 `main`；2026-12-12 切至 Go v4 生产，2026-12-13 为消除云厂商依赖已迁回本机 macOS 生产（原生二进制 + PM2 + LaunchAgent 每日定时 + 本机 PostgreSQL 17）**：PM2 托管 6 个常驻服务（`ia-marketdata` / `ia-research` / `ia-portfolio` / `ia-agent` / `ia-scheduler` 监听 `127.0.0.1:8791–8795`，`ia-gateway` 直接托管 `frontend/dist` 并监听 Tailscale `100.93.79.113:8787`，`ia-agent` 配置 `kill_timeout: 150000`、`treekill: false` 与按服务代理），配合 `pm2-logrotate` 与 `pm2 startup launchd`；每日任务由 macOS LaunchAgent `local.investment-assistant.go.daily`（周二至周六 11:30 CST）触发；经 `personal-vps` Nginx 公网 HTTPS/SSE 入口实测鉴权、前端资源、全部只读 `/api/*`、`agent mcp` 32 工具与 `agy` SSE 链路均打通。部署模板见 [deploy/pm2/README.md](../deploy/pm2/README.md)，设计文档见 [2026-12-13-migrate-local-pm2-design.md](specs/2026-12-13-migrate-local-pm2-design.md)，日常发版使用项目内 skill `.agents/skills/push-ia-prod/SKILL.md` |

v3.1.0 在第 2、3 步之外新增三样 v3 设计里没有的东西（[v3.1 设计](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md) §1）：**计划线**（一只股票一条跨天的线，状态七态，名额与替换）、**止损纪律**（买入即挂单、只上不下、移动止损、触及必须有交代）与**账户**（期初现金 + 出入金 + 成交算出现金、总资产与盈亏）。迁移 034 已在一次性库验证，2026-11-07 经用户授权在真实库执行；每日任务与页面服务同日上线，「连续 3 个定时交易日无人干预」待真实运行（spec §15 第 6 步）。

上线六步（每一步需用户单独授权）见 [v3.1 设计](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md) §15；其中第 6 步（连续 3 个定时交易日无人工干预产出简报）完成后更新本文件与 CHANGELOG 并发布 v3.1.0。

- v3 设计：[spec](specs/2026-11-05-agent-first-rebuild-design.md)（步骤与变化见 §15.6）；第一阶段实施：[plan](plans/2026-11-05-v3-facts-and-tools.md)（第 0、1 步与文档归档）
- v2 提前移除：[spec](specs/2026-11-06-v2-removal-design.md)、[plan](plans/2026-11-06-v2-removal.md)（第 5 步）
- v3.1：[spec](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md)、[plan](plans/2026-11-07-v3.1-plan-line-account-and-web.md)（第 2、3 步 + 计划线、止损纪律、账户）
- v3.2：[spec](specs/2026-11-08-v3.2-retrospect-research-and-page-polish-design.md)、[plan](plans/2026-11-08-v3.2-retrospect-research-and-page-polish.md)（第 6 步检验与复盘 + 研究与跟踪 + 页面的时间控件与金额）
- v3.2.1：[spec](specs/2026-11-09-v3.2.1-workbench-shell-and-data-views-design.md)、[plan](plans/2026-11-09-v3.2.1-workbench-shell-and-data-views.md)（工作台壳、纸面视觉与工具快照；[上线记录](archive/v3/operations/local-service.md#v321-上线四步2026-11-09-已执行)）
- v3.2.2：[spec](specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md)、[plan](plans/2026-11-10-v3.2.2-page-cards-and-tool-list.md)（今日与账户页卡片化、工具面板；2026-11-10 已发布，执行记录见 [local-service.md](archive/v3/operations/local-service.md#v322-上线两步2026-11-10-已执行)）
- v3.3：[spec](specs/2026-11-11-v3.3-account-cap-and-rotation-design.md)、[plan](plans/2026-11-11-v3.3-account-cap-and-rotation.md)（第 7 步账户维度：仓位上限 60%、换仓比较、部分卖出、换仓复盘；迁移 037；上线五步见 spec §14，第 1–4 步 2026-11-11 已执行，第 5 步观察中）
- v3.4：[spec](specs/2026-11-12-v3.4-multi-market-a-share-design.md)、[阶段一 plan](plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md)、[阶段二 plan](plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md)（第 8 步多市场：阶段一是市场档案、按市场分套的表、命令行与页面接口、市场开关，已上线并核对；阶段二是 A 股的数据来源与规则差异、每日任务与简报、迁移 038，代码与测试已落地，待上线 R0–R6；2026-11-19 已撤销，见第 9 步）
- v3.3.2：[spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)（第 9 步 A 股与市场档案移除；迁移 039；上线五步见 [migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)，前四步已于 2026-11-19 执行）
- v3.5：[spec](specs/2026-11-19-v3.5-watchlist-checkup-design.md)、[plan](plans/2026-11-19-v3.5-watchlist-checkup.md)（第 10 步关注名单与趋势体检；迁移 040；上线步骤见 [migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#040-与-v35-上线第-1-3-步已执行第-4-步待定时任务完成)，前三步已于 2026-11-20 执行）
- v3.6：[spec](specs/2026-11-20-v3.6-backtest-design.md)、[plan](plans/2026-11-20-v3.6-backtest.md)（第 11 步回测；迁移 041；代码与测试已在 `main`（2026-11-20），上线第 1–5 步已于 2026-11-20 执行、第 6 步（观察下一次定时简报、对话核对，再发布）待做，步骤与记录见 [migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察)；命令与运维见 [operations/backtest.md](operations/backtest.md)）
- v2 的路线与验收记录（已归档，只读）：[roadmap](archive/v2/roadmap/roadmap.md)

**顺序为 0 → 1 → 5 → 2 → 3 → 6 → 4。** 第 1 步完成后用户决定以 v3 为主要迭代方向，接受第 2 步完成前没有每日推送和页面，所以第 5 步提前做，让第 2、3 步在只剩 v3 的代码上开工（依据与范围见 [v2 移除设计](specs/2026-11-06-v2-removal-design.md)）。

2026-11-08 用户决定 v3.2 以第 6 步「检验与复盘」为主线（第 4 步概念学习要先单独开一轮设计讨论，排在其后）；同时提出两项：页面的时间控件与金额显示（两位小数、美元）、由用户主动发起对某一标的的研究（留记录并每天跟踪；研究转成的计划不占待入场名额）。三样合为 v3.2.0，spec 与 plan 见上；代码与测试已落地，2026-11-09 已执行上线第 1、2 步（迁移 035、页面服务重载），第 3、4 步待真实运行，见 v3.2 spec §13。

2026-11-11 用户提出账户维度的缺口（持仓 A 在、候选 B 进来时要不要换），决定上限先取 60%、换仓每 5 个交易日最多一次、缺省继续持有；合为 v3.3.0，排在 v3.2 之后，不改第 6 步的观察期安排。代码与测试已落地，上线需用户单独授权，见 v3.3 spec §14。

2026-11-12 为 v3.4 写 A 股设计时发现拆股之后日线口径的读法有缺陷（采集把拆股前的历史整段换成新口径，复查与周复盘假定它停在旧口径），同日核实并经用户同意修复，记为补丁 v3.3.1（见 [CHANGELOG](../CHANGELOG.md)）：只改读日线的一方，不改采集、不加迁移。v3.4 阶段一以这个修复为开工前提。

2026-11-12 用户批准 v3.4 设计：在美股之外加 A 股，两个市场并行；分两阶段，阶段一只做市场抽象与页面开关（美股行为不变），阶段二才做 A 股本身。阶段一的代码与测试已落地（含美股金样、市场档案、`cn` 表的建法、`--market`、`X-Market` 与 `GET /api/markets`、前端开关），2026-11-12 经用户授权上线第 1–3 步并核对通过（见 v3.4 spec §16）；第 4–7 步（A 股采集与事实任务、录入账户、安装定时任务、连续 3 个交易日产出简报）属阶段二，代码与测试已落地（见下一段），上线对应阶段二的 R0–R6。

2026-11-12 阶段二的代码与测试落地（`a9e746c` 至收尾提交，十二个 Task；见 [CHANGELOG](../CHANGELOG.md) 的 3.4.0）：A 股的数据层、规则差异、每日任务与简报按 plan 做完，三处与 spec 的出入（复权与送转没有备源、不校验买入当天的卖出成交、「明天开盘前」取代「今日操作」）写在 CHANGELOG 里。上线需用户逐步授权（R0–R6，第 4 步之前要先核对真实响应）。

2026-11-19 用户决定只做美股：A 股使用频率低、以后不会回来，第 8 步撤销，A 股的数据、规则、每日任务连同市场档案这一层全部拆掉，记为 v3.3.2（第 9 步，[spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)）。做法是整体恢复，不逐处手工拆：代码回到 v3.3.0 + v3.3.1 修复（`web/` 取 `e86ecb9`，其余取 `eee5c8c`），迁移 038 的文件、美股金样与 v3.4 的 spec 和两份 plan 保留。前提已核实：通读 v3.4 全部差异，美股没有非留不可的改动，被改的文件要么是从档案读一个与美股旧值相同的值，要么只在 A 股下才走到。新迁移 039 删除 schema `cn`，并撤掉 038 给美股表加的两张表、三个列与放宽的四条约束；其中 `v3_plans.confirmed_stop_quantity` 一并删除，因为美股只写不读（唯一的读取方是 A 股的「明天开盘前」），同样的股数从 v3.3 起就写在 `stop_order_confirmed` 事件的说明里，部分卖出后的提醒走已有的 `stop_quantity_stale`（spec §5.1）。038 已于 2026-11-12 在真实库执行；039 与上线五步都还没有执行，每一步需用户单独授权，见 [migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)。

2026-11-19 用户决定把选股的方式换掉：不再从纳指 100 里按两条触发规则筛、取前 5、占待入场名额、拿持仓换仓、另开研究，改成由用户自己维护关注名单（对话里说一个行业、agent 提名、用户确认才写入），系统每天对名单与持仓做体检，买入计划只来自三个买入信号，卖出按三个目标位分批、止损只上不下；记为 v3.5.0（第 10 步，第一期）。同日 spec 批准、plan 写成并实施，代码与测试在 `main`，上线需用户逐步授权。设计时替用户做的 16 条决定见 [spec §7](specs/2026-11-19-v3.5-watchlist-checkup-design.md)；实施中又替用户做的决定记在 [CHANGELOG](../CHANGELOG.md) 的 3.5.0。

2026-11-20 用户批准回测的设计，记为 v3.6.0（第 11 步）。用户定的四件事：回测用来给单只股票的买入信号找同类情形的参照（单只股票自己的样本太少，得不出胜率）；深度做到每个信号走完一份假设计划，不做账户层的资金曲线（用户同时只拿一到两只）；结果只展示、由用户决定，不自动拦截信号；股票池取标普 500 加纳指 100 的今日成分，按行业分组。其余 19 条由设计者定，见 [spec §7](specs/2026-11-20-v3.6-backtest-design.md)。设计审阅时确认每日采集有一个已知缺口开始起作用（拆股后早于 420 个自然日的日线停在旧口径，CHANGELOG 3.3.1 的已知限制），回测的设计绕开了它；修复当天另行提交（`d738c6e`，见 [CHANGELOG](../CHANGELOG.md)）。

2026-11-20 晚上（北京时间 22:15–22:50）用户一条消息授权上线 v3.6 的六个步骤（「完成上线6个步骤」），第 1–5 步执行了。第 1 步顺序做反了：操作员为了列出待执行的迁移运行了 `migrate --status`，入口不解析参数，直接应用了迁移 041，备份是紧接着取的，行数只有迁移之后的；已告知用户，用户说继续，教训写进了迁移文档（`migrate` 没有状态或预演选项，要看待执行的迁移就查 `schema_migrations`）。第 2 步取了 518 只股票的日线、新增 415 只行业分类，没有失败，`price_bars` 没变。第 4 步第一次真实运行（run 1）暴露了成交规则的缺陷：价格跳空到入场区间下方时计划在区间之下「成交」，一笔净 R 到 −56,166，超跌企稳的平均 R 为 −6.32；修成只在价格进入入场区间的那天成交（提交 `7faeb73`），重跑的 run 2 是页面展示的那次，三种信号的每笔平均 R 是 0.01、0.10、0.16，对照 0.10。第 5 步重载页面服务后，页面与接口核对通过。还没做的：真实计划卡上的参照块没有见到（没有待入场计划）、经过模型的对话工具没有核对（模型网关回 404，模型提供方被关了，与回测无关）、下一次定时简报（2026-11-21 11:30）没有观察；所以发布没有宣布，打 tag 与推送各需用户另行授权。记录见 [migrations-and-backup.md](archive/v3/operations/migrations-and-backup.md#041-与-v36-上线第-1-5-步已执行第-6-步待观察)。

## 三市场日频数据底座

特性分支已在一次性库通过迁移 042 与离线跨层测试。首次请求归一为 3 只个股与 13 只指数，缺页可在服务重建后补齐，完成后刷新档案无需再取历史。实网两轮验证覆盖有波动，A 股 3 个样本通过年度收盘和有效量额检查，指数任意两源全窗重叠为 10/13、8/13，生产路由内上限为 9/13、6/13，实际回退未验证。港股拆股和配股覆盖不足，保持 `partial`。A 股 2027 年日历待交易所核实。美股缺 Tiingo 密钥，港股半日市原始观测存在收盘冲突，北交所与部分指数双源未验证。 [运维与验收记录](operations/marketdata-foundation.md)

## 后续项（v3.5 之后）

- **回测**：已立项为第 11 步（v3.6.0），见上表。原文保留：v3.5 的信号计分只统计上线之后实际出现的信号，头几周是空的；三种买入信号的历史回放、三个目标位与最后一部分跟趋势走的持有天数与盈亏比，都要等回测给数。spec §5.0 里「几周到两三个月」的持有周期是从定义推出来的，不是测出来的。
- **第二期：全市场扫描**：数据驱动的提名（按体检与信号在全市场里找候选，而不是靠 agent 凭自己的知识提名）、同行业的估值比较，都需要全市场的数据，v3.5 只采集纳指 100 的日线（用于市场温度与行业强弱）。
- **上线后的观察**：连续三个交易日看体检与信号是否合理；「整理突破」与旧的「放量突破」接近、后者在旧系统的统计里评为不利，所以它带着问号上线，靠信号计分表观察。
- **仍在观察的 v3.3.2 第 5 步**：2026-11-20 11:30 的定时简报是否照常产出（与 v3.5 无关，状态不变）。

## 后续项（v3.4 之后）

以下五条随 A 股一起撤销（2026-11-19），保留原文备查。

- **2027 年休市表**：`config/calendars/sse.json` 只覆盖 2025-01-01 至 2026-12-31；交易所公布 2027 年的休市安排后补表，对照 baostock 日历核对。**简报从 2026-12-02 起（覆盖结束前不足 30 天）每天提醒**，2027-01-01 起日历未覆盖时 A 股的每日任务出「交易日历未更新到 2027 年」的错误简报。步骤见 operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）。上线之后第一件要跟的事。
- **`market_status` 三处重复读台账的清理**：「某个市场的表是否就绪」的判定读迁移台账的代码在 `db.market_status`、`migrate.py`（`--status`）与 `api/market.py`（页面的就绪探测）里各写了一份，与 A 股功能无关，收成一处。
- **聊天里的上下文芯片仍显示裸代码**：对话输入框上方的芯片（形如「移除 RKLB · 计划 #12」）与 ChatPanel 没有走 `tickerLabel`，A 股下显示 `600089.SH` 而不是带简称；页面其余位置已加简称（`lib/ticker-labels.test.ts` 守着）。
- **akshare 作为可选的第三备源**：参考项目 HKUDS/Vibe-Trading 的 A 股链是 腾讯 → 东方财富 → baostock → akshare（tushare、本地文件在其后）；本系统只有腾讯与 baostock 两级日线，复权事件更是只有 baostock 一个来源（spec 写的新浪复权接口拆不出送转比例，没有实现）。上线后若 baostock 不稳，再评估 akshare 或其他复权备源。
- **R3：对真实响应核对厂商字段**（上线门槛，不是可选项）：腾讯、baostock、中证指数公司（`tradingVol` 单位）、申万（行业代码格式与对照表）、东方财富（含停牌查询对结束日为空的持续停牌）、巨潮的字段名与单位目前只有手写夹具佐证，清单见 operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）。

本文件直接修改维护。
