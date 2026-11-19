# Roadmap（v3）

v3 重做的目标（spec §2 目标 1–3）：入口是 agent——每天一份简报回答「最近行情适合交易什么」，落到个股；先出草稿（规则算出的个股名单，不调模型，事实任务一结束就存在），再自动取前 5 只做二次确认并输出交易计划，之后可以在同一个工作区对话追问。

| 步 | 内容 | 版本 | 状态 |
| --- | --- | --- | --- |
| 0 | Pi 可行性验证 | v3.0.0 | 已完成（2026-11-05 十项检查 10/10 通过，见 [operations/pi-unattended.md](operations/pi-unattended.md)） |
| 1 | 事实层与工具面 | v3.0.0 | 已完成（迁移 032 已在真实库执行；2026-11-06 真实库成功路径试跑与真实 Pi 冒烟通过，见 [operations/v3-facts.md](operations/v3-facts.md)） |
| 5 | 旧系统下线（提前） | v3.0.0 | 已完成（2026-11-06）：后端、前端、概念卡与文档移除或归档；迁移 033 已在真实库执行；旧服务已 `bootout`（见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md)、[operations/local-service.md](operations/local-service.md)） |
| 2 | 每日简报 | v3.1.0 | 代码与测试已落地（`daily run` 五件事、错误日 / 重跑 / 补查、Discord 推送、LaunchAgent 模板）；**待上线**（装 LaunchAgent、连续 3 个定时交易日无人工干预，spec §15），见 [operations/daily-run.md](operations/daily-run.md) |
| 3 | 页面服务与对话 | v3.1.0 | 代码与测试已落地（外壳上的四块页面 + 设置面板、`/api/...` 接口、SSE 对话、运行时锁与设置）；**待上线**（重新加载页面服务），见 [operations/local-service.md](operations/local-service.md) |
| 4 | 概念学习 | — | 未开始 |
| 6 | 检验与复盘（v3.1 之外新增）：已结束计划的结果与按规则 / 形态 / 行业分组的胜率与盈亏比、未执行计划的假设结果、周报 | v3.2.0 | 代码与测试已落地（检验与复盘、研究与跟踪、页面的时间控件与金额）；2026-11-09 经用户授权上线前两步（备份与迁移 035、重建前端并重载页面服务，spec §13 第 1、2 步）；**待观察**（下一个定时交易日的研究复查与周五周报、对话里发起一份真实研究走一轮，spec §13 第 3、4 步，通过后发布 v3.2.0），v3.2.1 工作台壳与数据视图 2026-11-09 已发布（迁移 036、重建前端并重载服务、真实 Pi 冒烟通过），v3.2.2 页面卡片化与工具面板 2026-11-10 已发布（重建前端并重载服务、真实页面核对），见下方链接 |
| 7 | 账户维度：仓位上限与换仓比较（v3.1 / v3.2 之上新增）：总仓位上限 60%、钱不够时拿一只持仓与候选比较（继续持有 / 半仓换 / 全仓换，三道闸）、部分卖出、换仓复盘 | v3.3.0 | 代码与测试已落地（迁移 037、工具面 38 个、换仓记录与复盘、页面五处）；**2026-11-11 已上线**（spec §14 第 1–4 步：备份、迁移 037、重载页面服务、核对账户页）；**观察中**（第 5 步：第一次真实换仓比较，或连续 5 个定时交易日没有触发而简报正常）；tag `v3.3.0` 已打并 push（2026-11-12），见 [operations/migrations-and-backup.md](operations/migrations-and-backup.md#037-与-v33-上线五步第-1-4-步已执行第-5-步观察中)、[operations/local-service.md](operations/local-service.md#v33-上线五步第-1-4-步已执行第-5-步观察中) |
| 8 | 多市场：市场档案与 A 股（v3.4）：每个市场一份档案（币种、时区、日历、基准、涨跌色等）、每个市场一套同构的表（A 股在 schema `cn`）、命令行与页面接口按市场分开、页面市场开关；阶段二：A 股的数据来源与日线口径（腾讯、baostock、东方财富、巨潮等，主备源）、沪深 300 主板股票池与偏科技成长排序、T+1 / 涨跌停 / 每手 100 股 / 条件单、停牌、人民币钱袋、A 股每日任务（周一至周五 19:00）与简报的「明天开盘前」、迁移 038 | v3.4.0 | **已撤销（2026-11-19）**：A 股使用频率低，用户决定只做美股，市场档案一并拆掉，见第 9 步。该行最后一次更新的状态（原文保留备查，部分已过时：其后迁移 038 与阶段二上线步骤 R0–R3 已于 2026-11-12 至 11-13 执行，见 CHANGELOG 3.4.0 条目的「阶段二上线记录」）：**阶段一已上线并核对（2026-11-12，spec §16 第 1–3 步已执行，美股当天定时简报与账户数字照常、与上线前一致）；阶段二代码与测试已落地，待上线（阶段二上线步骤 R0–R6，每一步需用户单独授权，一步都没有执行）。** 阶段二不动美股行为（金样 `tests/test_us_golden.py` 逐字节守护）；真实库没有迁移 038、没有装 A 股的定时任务、线上页面服务与 `web/dist` 还是阶段一的版本；A 股数据源的字段名与单位全部是按手写夹具假设的，要在 R3 对真实响应逐项核对。步骤见 operations/local-service.md（该节已随 A 股移除）、operations/migrations-and-backup.md（该节已随 A 股移除）、operations/daily-run.md（该节已随 A 股移除）、operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）；阶段一的上线记录见 operations/local-service.md（该节已随 A 股移除）、operations/migrations-and-backup.md（该节已随 A 股移除） |
| 9 | A 股与市场档案移除：代码回到 v3.3.0 + v3.3.1 修复，迁移 039 删除 A 股那套表并撤销 038 | v3.3.2 | 代码与测试已落地；**上线五步的前四步已执行（2026-11-19：整库备份、迁移 039、重建前端并重载页面服务、清理仓库之外的 A 股产物，核对通过），第 5 步观察中**，见 [spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)、[operations/migrations-and-backup.md](operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中) |

v3.1.0 在第 2、3 步之外新增三样 v3 设计里没有的东西（[v3.1 设计](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md) §1）：**计划线**（一只股票一条跨天的线，状态七态，名额与替换）、**止损纪律**（买入即挂单、只上不下、移动止损、触及必须有交代）与**账户**（期初现金 + 出入金 + 成交算出现金、总资产与盈亏）。迁移 034 已在一次性库验证，2026-11-07 经用户授权在真实库执行；每日任务与页面服务同日上线，「连续 3 个定时交易日无人干预」待真实运行（spec §15 第 6 步）。

上线六步（每一步需用户单独授权）见 [v3.1 设计](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md) §15；其中第 6 步（连续 3 个定时交易日无人工干预产出简报）完成后更新本文件与 CHANGELOG 并发布 v3.1.0。

- v3 设计：[spec](specs/2026-11-05-agent-first-rebuild-design.md)（步骤与变化见 §15.6）；第一阶段实施：[plan](plans/2026-11-05-v3-facts-and-tools.md)（第 0、1 步与文档归档）
- v2 提前移除：[spec](specs/2026-11-06-v2-removal-design.md)、[plan](plans/2026-11-06-v2-removal.md)（第 5 步）
- v3.1：[spec](specs/2026-11-06-v3.1-plan-line-account-and-web-design.md)、[plan](plans/2026-11-07-v3.1-plan-line-account-and-web.md)（第 2、3 步 + 计划线、止损纪律、账户）
- v3.2：[spec](specs/2026-11-08-v3.2-retrospect-research-and-page-polish-design.md)、[plan](plans/2026-11-08-v3.2-retrospect-research-and-page-polish.md)（第 6 步检验与复盘 + 研究与跟踪 + 页面的时间控件与金额）
- v3.2.1：[spec](specs/2026-11-09-v3.2.1-workbench-shell-and-data-views-design.md)、[plan](plans/2026-11-09-v3.2.1-workbench-shell-and-data-views.md)（工作台壳、纸面视觉与工具快照；[上线记录](operations/local-service.md#v321-上线四步2026-11-09-已执行)）
- v3.2.2：[spec](specs/2026-11-10-v3.2.2-page-cards-and-tool-list-design.md)、[plan](plans/2026-11-10-v3.2.2-page-cards-and-tool-list.md)（今日与账户页卡片化、工具面板；2026-11-10 已发布，执行记录见 [local-service.md](operations/local-service.md#v322-上线两步2026-11-10-已执行)）
- v3.3：[spec](specs/2026-11-11-v3.3-account-cap-and-rotation-design.md)、[plan](plans/2026-11-11-v3.3-account-cap-and-rotation.md)（第 7 步账户维度：仓位上限 60%、换仓比较、部分卖出、换仓复盘；迁移 037；上线五步见 spec §14，第 1–4 步 2026-11-11 已执行，第 5 步观察中）
- v3.4：[spec](specs/2026-11-12-v3.4-multi-market-a-share-design.md)、[阶段一 plan](plans/2026-11-12-v3.4-phase1-market-profile-and-switch.md)、[阶段二 plan](plans/2026-11-12-v3.4-phase2-a-share-data-and-rules.md)（第 8 步多市场：阶段一是市场档案、按市场分套的表、命令行与页面接口、市场开关，已上线并核对；阶段二是 A 股的数据来源与规则差异、每日任务与简报、迁移 038，代码与测试已落地，待上线 R0–R6；2026-11-19 已撤销，见第 9 步）
- v3.3.2：[spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)（第 9 步 A 股与市场档案移除；迁移 039；上线五步见 [migrations-and-backup.md](operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)，前四步已于 2026-11-19 执行）
- v2 的路线与验收记录（已归档，只读）：[roadmap](archive/v2/roadmap/roadmap.md)

**顺序为 0 → 1 → 5 → 2 → 3 → 6 → 4。** 第 1 步完成后用户决定以 v3 为主要迭代方向，接受第 2 步完成前没有每日推送和页面，所以第 5 步提前做，让第 2、3 步在只剩 v3 的代码上开工（依据与范围见 [v2 移除设计](specs/2026-11-06-v2-removal-design.md)）。

2026-11-08 用户决定 v3.2 以第 6 步「检验与复盘」为主线（第 4 步概念学习要先单独开一轮设计讨论，排在其后）；同时提出两项：页面的时间控件与金额显示（两位小数、美元）、由用户主动发起对某一标的的研究（留记录并每天跟踪；研究转成的计划不占待入场名额）。三样合为 v3.2.0，spec 与 plan 见上；代码与测试已落地，2026-11-09 已执行上线第 1、2 步（迁移 035、页面服务重载），第 3、4 步待真实运行，见 v3.2 spec §13。

2026-11-11 用户提出账户维度的缺口（持仓 A 在、候选 B 进来时要不要换），决定上限先取 60%、换仓每 5 个交易日最多一次、缺省继续持有；合为 v3.3.0，排在 v3.2 之后，不改第 6 步的观察期安排。代码与测试已落地，上线需用户单独授权，见 v3.3 spec §14。

2026-11-12 为 v3.4 写 A 股设计时发现拆股之后日线口径的读法有缺陷（采集把拆股前的历史整段换成新口径，复查与周复盘假定它停在旧口径），同日核实并经用户同意修复，记为补丁 v3.3.1（见 [CHANGELOG](../CHANGELOG.md)）：只改读日线的一方，不改采集、不加迁移。v3.4 阶段一以这个修复为开工前提。

2026-11-12 用户批准 v3.4 设计：在美股之外加 A 股，两个市场并行；分两阶段，阶段一只做市场抽象与页面开关（美股行为不变），阶段二才做 A 股本身。阶段一的代码与测试已落地（含美股金样、市场档案、`cn` 表的建法、`--market`、`X-Market` 与 `GET /api/markets`、前端开关），2026-11-12 经用户授权上线第 1–3 步并核对通过（见 v3.4 spec §16）；第 4–7 步（A 股采集与事实任务、录入账户、安装定时任务、连续 3 个交易日产出简报）属阶段二，代码与测试已落地（见下一段），上线对应阶段二的 R0–R6。

2026-11-12 阶段二的代码与测试落地（`a9e746c` 至收尾提交，十二个 Task；见 [CHANGELOG](../CHANGELOG.md) 的 3.4.0）：A 股的数据层、规则差异、每日任务与简报按 plan 做完，三处与 spec 的出入（复权与送转没有备源、不校验买入当天的卖出成交、「明天开盘前」取代「今日操作」）写在 CHANGELOG 里。上线需用户逐步授权（R0–R6，第 4 步之前要先核对真实响应）。

2026-11-19 用户决定只做美股：A 股使用频率低、以后不会回来，第 8 步撤销，A 股的数据、规则、每日任务连同市场档案这一层全部拆掉，记为 v3.3.2（第 9 步，[spec](specs/2026-11-19-a-share-removal-design.md)、[plan](plans/2026-11-19-a-share-removal.md)）。做法是整体恢复，不逐处手工拆：代码回到 v3.3.0 + v3.3.1 修复（`web/` 取 `e86ecb9`，其余取 `eee5c8c`），迁移 038 的文件、美股金样与 v3.4 的 spec 和两份 plan 保留。前提已核实：通读 v3.4 全部差异，美股没有非留不可的改动，被改的文件要么是从档案读一个与美股旧值相同的值，要么只在 A 股下才走到。新迁移 039 删除 schema `cn`，并撤掉 038 给美股表加的两张表、三个列与放宽的四条约束；其中 `v3_plans.confirmed_stop_quantity` 一并删除，因为美股只写不读（唯一的读取方是 A 股的「明天开盘前」），同样的股数从 v3.3 起就写在 `stop_order_confirmed` 事件的说明里，部分卖出后的提醒走已有的 `stop_quantity_stale`（spec §5.1）。038 已于 2026-11-12 在真实库执行；039 与上线五步都还没有执行，每一步需用户单独授权，见 [migrations-and-backup.md](operations/migrations-and-backup.md#039-与-v332-上线五步前四步已执行第五步观察中)。

## 后续项（v3.4 之后）

以下五条随 A 股一起撤销（2026-11-19），保留原文备查。

- **2027 年休市表**：`config/calendars/sse.json` 只覆盖 2025-01-01 至 2026-12-31；交易所公布 2027 年的休市安排后补表，对照 baostock 日历核对。**简报从 2026-12-02 起（覆盖结束前不足 30 天）每天提醒**，2027-01-01 起日历未覆盖时 A 股的每日任务出「交易日历未更新到 2027 年」的错误简报。步骤见 operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）。上线之后第一件要跟的事。
- **`market_status` 三处重复读台账的清理**：「某个市场的表是否就绪」的判定读迁移台账的代码在 `db.market_status`、`migrate.py`（`--status`）与 `api/market.py`（页面的就绪探测）里各写了一份，与 A 股功能无关，收成一处。
- **聊天里的上下文芯片仍显示裸代码**：对话输入框上方的芯片（形如「移除 RKLB · 计划 #12」）与 ChatPanel 没有走 `tickerLabel`，A 股下显示 `600089.SH` 而不是带简称；页面其余位置已加简称（`lib/ticker-labels.test.ts` 守着）。
- **akshare 作为可选的第三备源**：参考项目 HKUDS/Vibe-Trading 的 A 股链是 腾讯 → 东方财富 → baostock → akshare（tushare、本地文件在其后）；本系统只有腾讯与 baostock 两级日线，复权事件更是只有 baostock 一个来源（spec 写的新浪复权接口拆不出送转比例，没有实现）。上线后若 baostock 不稳，再评估 akshare 或其他复权备源。
- **R3：对真实响应核对厂商字段**（上线门槛，不是可选项）：腾讯、baostock、中证指数公司（`tradingVol` 单位）、申万（行业代码格式与对照表）、东方财富（含停牌查询对结束日为空的持续停牌）、巨潮的字段名与单位目前只有手写夹具佐证，清单见 operations/cn-data-sources.md（cn-data-sources.md，已随 A 股移除）。

本文件直接修改维护。
