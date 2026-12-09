# 设计标准

前端（`frontend/`，React 19 + TypeScript + Tailwind v4 + shadcn/ui / Radix UI）的唯一设计规则：原则、令牌、布局、状态词汇、数据块五态、组件清单与 API、交互、图标与图表、文案。首版是 [v2.10 spec](specs/2026-10-30-v2.10-design-system-and-ui-refactor-design.md) §4 的原样落地（当时是 Svelte 版，第 6 期随 `web/` 一起换成 React 版，规则不变，路径与 props 按 React 版改写），再补上实际的文件路径、props 与令牌取值；此后**组件、令牌或交互规则变了，与代码同一个提交更新本文**（spec 冻结，本文是活的）。

**看效果**：`cd frontend && npm run dev`，打开 `#_ui`（组件画廊，只在开发模式存在，不进生产包）。画廊里有令牌、通用层全部组件、状态词汇、领域原语、数据块五态、图标，浅 / 深色可切换；改组件先在画廊里看一遍。

**守护**：`frontend/src/design-guards.test.ts` 静态检查 `frontend/src`（测试文件与 `src/test/` 除外）：页面里不得有原色类名（`red-600`、`white` 等）、十六进制 / `rgb()` `hsl()` `oklch()` 字面量、emoji、`<style>` 块、裸 `<button>`（只有 `components/ui/button.tsx` 可以用）、`dangerouslySetInnerHTML`、原生 `confirm` / `alert` / `prompt`。违反即测试失败。守护是正则检查，仍能绕过的写法：`confirm(变量)`、CSS 命名色（`text-[red]`、`style={{ color: 'red' }}`）、`createElement('button')`——审查时要看，不能只靠测试。

---

## 1. 原则

1. **先把状态说清，再谈好看。** 每个数据块必须能表达五态之一：加载中 / 无数据 / 没算 / 降级 / 失败（第 5 节）；没有「看起来正常但其实是空」的状态。
2. **数字可追溯。** 任何统计数字旁边或所在块的页头，能看到口径版本（`calc_version` 之类）、样本量、截止时间或数据时点中的相关项；没有样本量不给均值（沿用 v2.7 规则）。
3. **视图与抽屉紧凑，对话从容。** 表格、卡片与抽屉保持紧凑密度；对话正文 13px / 行高 1.55，限宽 760px 居中，回合之间 14px。
4. **一致胜于新颖。** 同一含义全站一个写法、一个颜色、一个组件；新需求先查标准，标准没有再加组件并更新标准。
5. **可读的中文。** 中文字体栈、中文标点、「」引号、数字与单位之间半角空格、时间标注时区（沿用 `fmtBeijing`）。

## 2. 令牌

令牌定义在 `frontend/src/styles/tokens.css`（值），`frontend/src/styles/app.css` 用 `@theme inline` 映射成 Tailwind 类（`bg-card`、`text-muted-foreground`、`border-border`……）。**一律十六进制**（`#rrggbb` / `#rrggbbaa`）：画布类图表库（lightweight-charts、ECharts 一类）的颜色解析不认 oklch 或 `var()` 链，重建图表时要遵守。只采用 shadcn 的命名，不采用其默认取值；没有 `--secondary`、`--accent`、`--sidebar-*`。

| 组 | 令牌 | 规则 |
| --- | --- | --- |
| 表面 | `--background`、`--card`、`--muted`、`--border`、`--ring` | 页面底、卡片 / 表面、次级表面、边框、焦点圈；只这五个层次（另有 `--popover`、`--input` 给浮层与输入框） |
| 文字 | `--foreground`、`--muted-foreground` | 正文与次要文字两级；不再有第三种灰。注意 `muted` 是次级**表面**，次要**文字**是 `text-muted-foreground` |
| 强调 | `--primary` / `--primary-foreground` | 唯一的强调色（浅色墨黑，深色反色），用于主按钮、当前导航、链接 |
| 状态 | `--success`、`--warn`、`--destructive`、`--info`、`--running`、`--neutral` 各带 `-foreground` | 对应状态语气（第 4 节）；**页面里不得出现原色类名**（`red-600`、`amber-700`、`sky-500`……） |
| 涨跌 | `--up`、`--down` | 美股约定绿涨红跌，只用于价格 / 收益数值，不用于状态 |
| 图表 | `--chart-rule`、`--chart-own`、`--chart-agent`、`--chart-fill`、`--chart-grid` | 规则 / 自定 / Agent 三种来源各一色（图表里的价位线、对比线共用），其余序列用 `--chart-1…5`（色相与三种来源色、涨跌色拉开，K 线上的 MA 线不会与价位线撞色；`tokens.test.ts` 检查） |
| 字号 | `text-xs` 12 / `text-sm` 13 / `text-base` 14 / `text-lg` 16 / `text-xl` 20，五档界面字号（行高 16 / 18 / 20 / 24 / 28）；对话另用 `text-chat` 13px / 1.55 | 页面正文 `text-sm`，表格 `text-xs` 或 `text-sm`，页面标题 `text-lg`，不再用 `text-2xl` 以上 |
| 间距 | Tailwind 4px 基数，组件内 `1 / 2 / 3`，块间 `4 / 6`，页内分段 `8` | 不用 `.65rem`、`1.2rem` 这类自写值 |
| 圆角 | 控件 `--radius` 8px，卡片 / 输入框 12px，用户气泡 14px | `rounded-xs/sm/md/lg` → 8px，`rounded-xl` → 12px，`rounded-2xl/3xl/4xl` → 14px；`rounded-full` 不变 |
| 阴影 | `--shadow-1`、`--shadow-2` 只给 Popover / Sheet / Dialog 等浮层 | 卡片、按钮与输入框无阴影 |
| 动效 | 过渡 150ms，仅颜色与透明度；运行中状态用边框脉冲（`animate-running`，沿用 `NodeGraph`）；不做进场动画 | `prefers-reduced-motion` 时全部关闭 |
| 深浅色 | `[data-theme]`（`light` / `dark`）两套令牌值；首次打开跟随系统（`prefers-color-scheme`），用户切换后记本地（`lib/theme.ts`） | 两套都要满足 WCAG AA 对比（正文 4.5:1、次要文字 3:1）；每个状态色都在两套里各调一次 |

### 令牌实际取值

对比度是该色作文字时落在 `--card` 上的 WCAG 对比度（`frontend/src/styles/tokens.test.ts` 逐条断言 ≥ 4.5，深浅两套）。

| 令牌 | 浅色 | 深色 | 浅色对比度 | 深色对比度 |
| --- | --- | --- | --- | --- |
| `--background` | `#fafafa` | `#0f0f0f` | | |
| `--card` / `--card-foreground` | `#ffffff` / `#1a1a1a` | `#171717` / `#ededed` | 17.40 | 15.31 |
| `--popover` / `--popover-foreground` | `#ffffff` / `#1a1a1a` | `#171717` / `#ededed` | | |
| `--muted` | `#f2f2f2` | `#222222` | | |
| `--border` / `--input` / `--ring` | `#ececec` / `#e0e0e0` / `#1a1a1a` | `#2a2a2a` / `#3a3a3a` / `#ededed` | | |
| `--foreground` | `#1a1a1a` | `#ededed` | 17.40 | 15.31 |
| `--muted-foreground` | `#6b6b6b` | `#9a9a9a` | 5.33 | 6.37 |
| `--primary`（`-foreground`） | `#1a1a19`（`#ffffff`） | `#ededed`（`#111111`） | 17.42 | 15.31 |
| `--success`（`-foreground`） | `#15803d`（`#ffffff`） | `#22c55e`（`#052e16`） | 5.02 | 7.87 |
| `--warn`（`-foreground`） | `#b45309`（`#ffffff`） | `#f59e0b`（`#1c1002`） | 5.02 | 8.35 |
| `--destructive`（`-foreground`） | `#dc2626`（`#ffffff`） | `#f87171`（`#2a0a0a`） | 4.83 | 6.48 |
| `--info`（`-foreground`） | `#1d4ed8`（`#ffffff`） | `#60a5fa`（`#0a1a33`） | 6.70 | 7.05 |
| `--running`（`-foreground`） | `#6d28d9`（`#ffffff`） | `#a78bfa`（`#1e1136`） | 7.10 | 6.59 |
| `--neutral`（`-foreground`） | `#475569`（`#ffffff`） | `#94a3b8`（`#0b0f14`） | 7.58 | 6.99 |
| `--up` / `--down` | `#15803d` / `#dc2626` | `#22c55e` / `#f87171` | 5.02 / 4.83 | 7.87 / 6.48 |
| `--chart-rule` / `-own` / `-agent` | `#2563eb` / `#b45309` / `#7c3aed` | `#60a5fa` / `#f59e0b` / `#a78bfa` | 5.17 / 5.02 / 5.70 | 7.05 / 8.35 / 6.59 |
| `--chart-fill` | `#64748b2e` | `#94a3b838` | | |
| `--chart-grid` | `#e5eaf0` | `#1f2a38` | | |
| `--chart-1…5` | `#0e7490 #a21caf #475569 #4d7c0f #be185d` | `#22d3ee #e879f9 #94a3b8 #a3e635 #f472b6` | 均 ≥ 4.99 | 均 ≥ 6.7 |
| `--shadow-1` / `--shadow-2` | `0 1px 2px rgba(15,23,42,.06)` / `0 14px 35px rgba(15,23,42,.08)` | `0 1px 2px rgba(0,0,0,.4)` / `0 14px 35px rgba(0,0,0,.5)` | | |
| `--radius` | `8px`（只在 `:root`，形状不随主题变） | | | |

标题（`Card.Title`、`PageHeader`、`Section` 与壳面板标题）统一 `font-serif font-semibold`（600）：`"Songti SC", "Noto Serif CJK SC", "Source Han Serif SC", Georgia, serif`；正文保持 Inter 与现有中文系统字体栈，不下载新字体。

要点：

- 浅色 `--success` / `--up` 从旧的 `#16a34a`（白底 3.3:1，不达标）改为 `#15803d`。
- 状态色淡底上的同色文字达不到 AA（浅色下 `success` / `warn` / `destructive` 只有约 3.7–4.0），所以 `StatusPill` 的文字用 `text-foreground`，语气由圆点、边框和淡底表达（第 4 节）。
- 浮层遮罩没有专用令牌：浅色 `bg-foreground/40`，深色 `dark:bg-background/70`。
- 画布库读不了 CSS 变量：重建图表时要在挂载与主题切换时把上表解析成十六进制（见第 8 节）。

## 3. 布局

- **应用壳**：`shell/Shell.tsx` 提供三栏：左栏展开 208px / 折叠 56px，右侧抽屉 288px，中心由页面路由提供（完整视图满宽，对话由消费者限宽 760px）。顶栏切换仪表 / 行情 / 定时任务，当前面板再点一次关闭；桌面 `Esc` 不关抽屉。< 1024px 左栏与抽屉共用一个 `Sheet`，左右切换，始终只有一个面板打开；关闭后焦点回到触发按钮。`App.tsx` 是工作台根组件，主题、Tooltip 与 Toaster 在 `main.tsx` / `App.tsx` 提供。
- **页头**（每个路由与每个大段落一致）：标题 + 口径 / 时点 / 版本的一行次要文字 + 右侧动作区（**至多一个主按钮**，其余描边或链接）。用 `PageHeader`。
- **分段**：`Section`（标题 + 可选说明 + 内容），不嵌套超过两层；完整视图上的一类数据（一张表、一组指标、简报的一个小节）可以装进一张卡来标出边界；仍然不把列表的每一行做成一张卡。
- **网格**：桌面 ≥ 1024px 两栏或四栏；768–1023 两栏；< 768 单栏。
- **窄屏（< 768px）**：字段多的表以**行转卡**呈现（每行变一张紧凑卡，字段名在左，`DataTable` 的 `cards="narrow"`）；其余表格横向滚动。不做 < 375px。判断窄屏用 `useMedia(NARROW_QUERY)`（`frontend/src/lib/media.ts`，查询串 `(max-width: 767px)`）；没有 `matchMedia`（jsdom、旧浏览器）时按桌面。

## 4. 状态词汇与语气

全站状态词统一进 `frontend/src/lib/status.ts` 一张表：`TONES`（领域 → 键 → 语气）与 `LABELS`（领域 → 键 → 中文）。`StatusPill` 只认这张表，**不认识的键在开发模式抛错、在生产显示中性灰加原键**。

| 语气 | 令牌 | 用于 |
| --- | --- | --- |
| `success` | `--success` | 成功、已完成、已审定、已连接、`adopted`、`executed`、`knowledge.active` |
| `warn` | `--warn` | 降级、部分成功、待审定、起草中、`not_computed`、`insufficient` |
| `danger` | `--destructive` | 失败、起草失败、`error`、`rejected`、需要重新登录 |
| `info` | `--info` | 入场期 `entry`、修订版、新版本、提示类说明 |
| `running` | `--running` | 运行中、复查中、登录中、轮询中（带脉冲） |
| `neutral` | `--neutral` | 跳过、未开始、已结束、过期、被取代、已平仓、只手动、旧版本运行 |

颜色只表达语气，**文字必须同时出现**（不只靠颜色）。

### 领域与逐键语气

每个域对应 v2 后端的一个状态来源（后端已随 v2 移除，「来源」列保留为各域含义的出处；词表不再有测试对照后端枚举）。同名键按域区分：`node` / `run` 的 `pending`（未开始）是 `neutral`，`execution.pending`（入场期，未成交）是 `info`，`connection.pending`（登录中）是 `running`。

| 域 | 来源（后端） | 键 → 语气 |
| --- | --- | --- |
| `node` | `stage_runs.status` + 页面推导的 `pending` / `running` | `success` 成功；`partial`、`degraded` 警告；`failed` 危险；`skipped`、`pending` 中性；`running` 运行中；运行一览的 `missing`（缺证据）警告、`not_recorded`（未记录）中性，文字照抄 Python 版运行一览的原文（`run_overview.py` 已随 Python 删除，词汇表以 `lib/status.ts` 为准） |
| `run` | `job_reports.status`（`success` / `degraded` / `error`）+ `node` 的全部值 | 同 `node`，另 `error` 危险 |
| `chain` | `timeline.CHAIN_STATES` | `entry` 信息；`holding` 成功；`exiting` 警告；已结束类 `legacy`、`invalidated`、`closed_by_decision`、`position_closed`、`superseded`、`expired` 全部中性 |
| `fetch` | `data_fetch_runs.status` | `success` 成功；`partial` 警告；`failed`、`error` 危险；`skipped` 中性；`running` 运行中 |
| `agent` | `agent.STATUSES` | `ok` 成功；`pass`（不建议买入）、`skipped` 中性；`rejected`、`error` 危险 |
| `connection` | `agent_connections.status` + `no_sharing` / `unknown` | `connected` 成功；`pending` 运行中；`needs_login` 危险；`no_sharing` 警告；`disconnected`、`unknown` 中性 |
| `card` | `retro.CARD_STATUSES` | `reviewed` 成功；`to_review`、`drafting` 警告；`draft_failed` 危险 |
| `retro` | 周 / 月复盘运行结果（`RETRO_STATUS_TEXT`） | `reviewed`、`generated` 成功；`to_review`、`drafting` 警告；`draft_failed`、`error` 危险；`reused`、`already_sent` 中性；`reminded` 信息 |
| `push` | `RETRO_PUSH_TEXT`（其余「未发送」原因原样显示） | `sent` 成功；`manual_run`、`not_sent` 中性 |
| `execution` | `execution.STATUSES` ∪ `CHAIN_STATUSES` ∪ `retro.EXECUTION_STATUSES` | `adopted`、`executed` 成功；`pending` 信息；`unplanned`（计划外成交）警告；`out_of_validity`、`not_executed` 中性 |
| `knowledge` | `knowledge_status.status` | `active` 成功；`archived` 中性 |
| `instruction` | `timeline.INSTRUCTION_TEXT` | `hold` 中性；`sell_half` 警告（有动作要做）；`exit` 危险（最醒目，旧界面就是红色加粗）；`no_plan` 信息 |
| `system` | 健康检查状态（`up` / `degraded` / `down` / `unknown`；产生它的 Python 版 `services/health.py` 已删除，词表保留） | `up` 成功；`degraded` 警告；`down` 危险；`unknown` 中性 |
| `consistency` | `derivation.CONSISTENCY_TEXT`（计划推导核对） | `consistent` 成功；`mismatch` 危险；`incomplete` 警告 |
| `block` | 数据块状态（`DataBlock`、`MetricValue`、`SampleSize`、`CutoffTime`） | `not_computed` 没算、`insufficient` 样本不足，都是警告 |
| `account` | `accounts.status` | `active` 成功；`closed` 中性 |
| `paper_order` | `paper_orders.status` | `pending` 信息；`filled` 成功；`voided`、`expired`、`cancelled` 中性；`rejected` 危险 |
| `paper_decision` | `paper_decisions.status` | `ok` 成功；`skipped` 中性；`rejected` 危险 |
| `reconcile` | 账户对账结果（`RECONCILE_TEXT`） | `matched` 成功；`mismatch` 危险（文字「待核对」）；`no_ledger` 中性（文字「暂无账本权益」） |
| `research_request` | 请求五态 + 结论版本 error 的共用展示域 | queued 信息；running 运行中；waiting_data 警告；concluded 成功；closed 中性；error 危险 |
| `proposal` | roadmap_proposals.status | proposed 信息；approved 成功；rejected、superseded 中性 |
| `portfolio_verdict` | 硬检查 verdict | ok 成功；blocked 危险；deferred 警告 |
| `data_request` | data_requests.status | queued 信息；fetched 成功；failed 危险；deferred 警告 |
| `feature_flag` | 功能当前值 | enabled 成功；disabled 中性 |
| `roadmap_version` | roadmap_versions.status | planned 信息；in_progress 运行中；engineering_done 成功；user_acceptance_pending 警告；done 成功；dropped 中性 |
| `plan` | v3.1 计划线状态（`GET /api/plans` 的 `status`） | pending 待入场信息；open 已买入成功；closed、expired、invalidated、replaced、cancelled 五种已结束状态全部中性 |
| `plan_action` | 「下一个交易日的操作」六种（`next_action.kind`，v3.1 spec §7.4；v3.5 加 `target_sell`、去掉 v3.3 的 `rotation_sell`）；固定文案来自接口 `text`，`stop_order` 的「需上调」变体用 `StatusPill` 的 `text` 覆盖 | stop_hit_unresolved 危险、sell_next_open 与 target_sell（到目标位，开盘卖出）警告（警示语气）；unchecked、stop_order 信息、hold 中性（常规） |
| `stop_order` | 持仓的止损挂单状态（`stop_order_status`） | none 中性；needs_raise 警告；confirmed 成功 |
| `retro_tag` | v3.2 复盘偏差标签（`execution.retrospect` 的 `tag.code`）+ `followed`（照做） | followed 成功；not_filled（未买入：价格未进入场区间）中性、不算偏差；七个偏差代码（not_bought_in_zone、entry_out_of_zone、over_bought、stop_order_missing、late_sell_after_stop、late_sell_after_instruction、early_sell、over_cap（买入后超出仓位上限，v3.3））全部警告。带 N 的两个（晚卖 N 个交易日）由组件拼句后经 `StatusPill` 的 `text` 传入，表里存不带数字的文案 |
| `regime` | 市场热度 | risk_on 进攻成功；neutral 中性；risk_off 防守警告；insufficient 样本不足警告 |
| `etf_state` | ETF 强弱 | strong 强成功；mixed 混合、weak 弱中性 |
| `write` | 写入结果 | written 已写入成功；preview 待确认警告；replayed 重放中性 |
| `tool_write` | 工具目录的写入类型 | direct「写入」、confirm「写入 · 先确认」，均为 neutral |
| `daily_run` | 定时任务展示 | final 成功；draft 降级警告；error 失败危险；unfinished 未做完警告；pending 待运行中性；running 运行中 |

### 合并实施的五组中文（v2.12–v2.15 词表）

`research_request`、`proposal`、`portfolio_verdict`、`data_request`、`feature_flag` 五个域的中文直接写在 `status.ts` 的 `LABELS` 里（原来的独立常量与跨端 sync 测试已随 v2 移除）。

与 spec §4.4 表的差异（D16）：表里写的 `green` / `yellow` / `red`、`done`、`gate_hold` 等在后端没有对应枚举（数据族卡显示的是拉取记录状态，即 `fetch` 域），不进词汇表；旧 `StatusPill` 的这几个键无调用方。

`chain.invalidated`（已作废）在表里是 `neutral`，不是 spec 表里「作废 → danger」的字面读法：它是链的终态（`ENDED_STATES`），整行本来就置灰（`muted`），属于「已结束」一类，与 `expired`、`position_closed` 同列；`danger` 留给真正的异常（失败、出错、校验未通过、需要重新登录）。

### 维护 `lib/status.ts`

1. **多了一个状态值**：先在 `TONES` 对应域里加一行键（**每个域保持单行** `domain: { key: 'tone', … },`，键可裸写或用单引号，不用展开运算符，便于逐行比对），再在 `LABELS` 里补中文，然后才在页面里用。中文直接写在 `LABELS` 里，不从业务模块引用。
2. **新域**：加进 `StatusDomain` 联合、`TONES`、`LABELS` 三处；`components/domain/domain.test.tsx` 会检查每个键都有中文、两张表的域一致。
3. **带占位符的文案**（`execution.adopted` 是「已采纳（{date} 成交 {quantity} 股）」）：`StatusPill` 的 `text` 传填好的句子，语气仍取自表。
4. `node` 域比 `run` 多运行一览才有的 `missing`（缺证据）/ `not_recorded`（未记录）；`execution` 域多周复盘 `by_execution` 的键 `unplanned`（计划外成交）。
5. 开发模式未知键会抛 `unknown status: <域>.<键>`，这是有意的：新状态必须先进表。生产环境不抛，显示原键 + 中性灰。

## 5. 数据块五态

每个取数的块（页面、段、卡、表）用同一个 `DataBlock` 包装，必选 `state`：

| 态 | 显示 | 文案规则 |
| --- | --- | --- |
| `loading` | `Skeleton`，形状接近最终内容（`skeleton`：`row` 一行 / `block` 一块 / `table` 表头加五行） | 不写字（容器带 `aria-busy` 与 `aria-label="加载中"`） |
| `empty` | 一行次要文字 | 写**为什么空**：「无持仓」「今日无触发」「暂无成交」——是业务上的「无信号」 |
| `not_computed` | 一行次要文字 + `warn` 徽标「没算」 | 写**缺什么**：「缺资金快照，未计算股数」「样本 3 个，少于 5 个不给均值」——与 `empty` 严格区分（roadmap §2 原则 3） |
| `degraded` | 内容照常显示 + 顶部 `Alert`（warn） | 写**哪部分不全**与原因：「Yahoo 空结果，日线用上一交易日」「概念卡暂不可用：<原因>」 |
| `error` | `Alert`（danger）+ 重试按钮（若可重试） | 原因来自接口 `{"error": "<代码>"}` 的中文映射，不显示原始英文码与堆栈 |

另有 `ready`：只渲染内容。页面级错误（整页取不到）用同一组件撑满内容区（`page`，只对 `loading` / `empty` / `not_computed` / `error` 生效并居中；`ready` / `degraded` 照常满宽渲染内容）；块级错误只占该块。**调用方必须给 `empty` / `not_computed` 传 `message`**（写为什么空、缺什么）；组件内的默认文案（`empty` 「暂无数据」、`degraded` 「部分数据不全」、`error` 「加载失败」）只是兜底，页面上出现兜底文案就是漏写。**禁止**用空白、`—`、`null`、`undefined` 表达以上任一态。`MetricValue`、`CutoffTime`、`SampleSize`、`PlanLevels` 缺值时自带「没算」徽标或文字，不透传 `fmtBeijing` 返回的「—」。

## 6. 组件清单

通用层在 `frontend/src/components/ui/`（shadcn/ui 的组件，`components.json` 指向这里，样式已按第 2 节改写；底层是 Radix UI），领域层在 `frontend/src/components/domain/`（自写）。页面组合这两层的原语与按页面分的组合件（`features/<页面>/`、`shell/`，见 6.2 各表），不自己拼样式。以下路径除特别写明外都相对 `frontend/src/components/`。

### 6.1 通用层

导入路径形如 `import { Button } from '@/components/ui/button'`（`@` 指 `frontend/src`）。

| 组件 | 路径与 API | 规则 |
| --- | --- | --- |
| `Button` | `ui/button.tsx`：`variant`：`primary` / `outline`（默认）/ `ghost` / `link` / `destructive`；`size`：`sm`（28px，表格内）/ `md`（32px，默认）/ `icon`（28px 方形：主题切换、关闭）；`busy`（禁用 + `aria-busy` + 转圈）、`busyText`（忙时替换文案）；`asChild`（用 Radix `Slot` 把样式给子元素，如 `<a>`） | 一个页头或一段至多一个 `primary`；`outline` 用 `border-input`（1px `--input`）；导航用 `<a href>`，动作类的下划线按钮用 `variant="link"`；`link` 的 `sm` / `md` 都是 `h-auto px-0`，可内嵌在文字里 |
| `Badge` | `ui/badge.tsx`：无 `variant`，只有中性底；`asChild` 渲染成 `<a>` | 不直接用；由 `StatusPill` 加语气 |
| `DataTable`（`Table`） | `domain/DataTable.tsx`：`columns: Column<T>[]`（`key`、`header`、`align: 'left' \| 'num' \| 'center'`、`title` 表头提示、`cell(row)` 自定义单元格、`value` 纯文本取值、`cardLabel`、`hideInCards`）；`rows` 或 `groups: RowGroup<T>[]`（`key`、`label`、`rows`、`muted`、`collapsible`、`open` 初始状态、`onToggle`）；`rowKey`；`caption`；`headerGroups`（分组表头）；`expandable(row)` + 受控的 `expanded` / `onExpandedChange`；`muted(row)`；`cards: 'never' \| 'narrow'`；`ariaLabel`（给 `<table>` 和卡片列表一个可访问名称，不出现可见 caption）；`expandLabel(row, open)`（行展开按钮的可访问名称，默认「展开详情」，例如 `展开 MU` / `收起 MU`）；`pageSize`（默认 50，「显示更多」）；`sticky`（默认 true）。底层 `ui/table/` 的 `Table.Root` 有 `containerClass` | 数字列 `align: 'num'`；状态列用 `StatusPill`；已结束 / 作废 / 被取代的行置灰（`muted`），不删不隐藏；展开按钮可用 `Enter`，名称恒为「展开详情」、状态在 `aria-expanded`；空表接 `DataBlock` |
| `ConfirmDialog`（`Dialog`） | `domain/ConfirmDialog.tsx`：`open` + `onOpenChange`、`title`、`consequence`（后果一句话）、`actionLabel`（动作名，不写「确定」）、`destructive`、`busy`、`onConfirm`、`confirmDisabled`（只禁用动作按钮，如必填项还没填）、`children`（可选的表单体，渲染在说明与按钮之间，如作废理由） | 不可逆动作必经；**确认后不自动关**，调用方做完事再 `open = false`；`busy` 时 `Esc` / 遮罩 / 取消都不响应；初始焦点在「取消」（有表单体时也一样；`busy` 时两个按钮都禁用），关闭后焦点回到打开前的元素；底层 `ui/dialog.tsx`（Radix `Dialog`）内容渲染在 Portal |
| `Sheet` | `ui/sheet.tsx`：`SheetContent` 的 `side`、`width: 'sm' \| 'lg'`（24rem / 40rem，窄屏全宽，默认 `sm`） | 右侧抽屉 |
| `Tabs` | `ui/tabs.tsx`（Radix `Tabs`） | 只用于**不改地址**的页内页签；方向键 / `Home` / `End` 由 Radix 负责。本版除画廊外没有页面使用它，保留为备用原语 |
| `TabNav` | `domain/TabNav.tsx`：`label`、`items: { href, label, current, badge?, badgeLabel? }[]`；`badgeLabel` 写成角标的 `aria-label` 与 `title`（如「待审定 2 张」），没给就保持原样 | 路由级页签（一个分区的子页）是**导航**：链接 + `aria-current="page"`，不是 `tablist`（D12）。已知取舍：角标的 `aria-label` 挂在无角色的 `<span>` 上，非 Chrome 的读屏器不一定读出，所以角标的数字旁仍应有可见文字 |
| `Field` | `domain/Field.tsx`：`label`、`id`、`hint`、`error`、`required`；`children` 是输入控件，`id` 与 `aria-describedby` 由调用方按 `id` 写 | 标签在上，说明与错误在下（错误 `role="alert"`，输入框 `aria-describedby`）；必填 `*` 画在标签旁、不在 `<label>` 内；数字字段 `inputmode="decimal"` 右对齐 |
| `Input` / `Textarea` / `Select` / `Label` | `ui/input.tsx`、`ui/textarea.tsx`、`ui/select.tsx`、`ui/label.tsx`；`SelectTrigger` 的 `size`：`sm` / `md` | 放进 `Field` 使用；`Input` 的普通与文件分支都用 `rounded-xl`（12px）。新页面优先用 `Select` / `Collapsible` |
| `Tooltip` | `ui/tooltip.tsx`：`Tooltip` / `TooltipTrigger` / `TooltipContent`；`TooltipProvider` 在应用根提供，默认延迟 300ms | 图标按钮的标签；表头缩写说明 |
| `Popover` | `ui/popover.tsx` | 就地展开的小浮层（同一页同时只开一个、`Esc` 收起） |
| `Collapsible` | `ui/collapsible.tsx`：`Collapsible` / `CollapsibleTrigger` / `CollapsibleContent` | 折叠段、已结束组。关闭态的内容留在 DOM 里带 `hidden` |
| `Alert` | `ui/alert.tsx`：`variant`：`info`（默认，`role="status"`）/ `warn` / `danger`（`role="alert"`）；`role` 可覆盖；配 `AlertTitle`、`AlertDescription` | 取代各处 `role="alert"` 的 `<p>` |
| `Skeleton` | `ui/skeleton.tsx`：一个 `animate-pulse` 的块，用 `class` 定尺寸；行 / 块 / 表三种预设在 `DataBlock` 里 | |
| `Toast` | `ui/sonner.tsx`：`notify.success(msg)` / `notify.info(msg)`（3 秒自动消失）、`notify.error(msg)`（不自动消失，带「关闭」按钮）；`Toaster`（同一文件，sonner）在应用根挂载，主题读 `lib/theme.ts` | 操作结果；没有 `matchMedia` 时 `Toaster` 不渲染，页面测试里改为断言对 `notify` 的调用 |
| `Separator`、`Card` | `ui/separator.tsx`、`ui/card.tsx`（`Card`、`CardHeader`、`CardTitle`、`CardDescription`、`CardContent`、`CardFooter`） | 布局用；完整视图上可用卡片界定一类数据（一张表、一组指标、简报的一个小节），仍不把列表的每一行做成一张卡；`Card` 用 `rounded-xl`（12px）与 1px `border-border`，无阴影 |

### 6.2 领域层

导入路径形如 `import { StatusPill } from '@/components/domain/StatusPill'`。

| 组件 | props | 职责 |
| --- | --- | --- |
| `StatusPill` | `{ domain: StatusDomain; value: string; text?: string; title?: string }` | 按第 4 节词汇表显示状态：圆点 + 文字，`running` 语气带 `animate-running`；`text` 覆盖文字（填好占位符的模板），语气不变；`title` 写原因。DOM 带 `data-domain` / `data-status` / `data-tone` |
| `VersionChip` | `{ version: number \| string; latest?: number \| null; href?: string; latestHref?: string; ref?: string }` | 数字版本保持 `第 k 版` 与最新版本链接；合并实施扩展字符串版本用于账户 agent_version，显示真实版本标识；`reference`（`concept:<id>@<v>` / `know:<id>@<v>`；React 里 `ref` 是保留属性，所以改名）作原生 `title`，同时放 `data-ref` |
| `CutoffTime` | `{ at: string \| null \| undefined; label?: string }`（默认「截止」） | `{label} {fmtBeijing(at)}`，后缀是 `fmtBeijing` 的「北京」（D17，`lib/format.ts` 不改）；`<time datetime>` 的 `title` 是相对时间（「3 小时前」「45 分钟前」「2 天前」「刚刚」）；`at` 为空显示 `StatusPill block.not_computed`，不透传「—」；无法解析的值原样显示、不带提示 |
| `SampleSize` | `{ n: number \| null; min?: number }`（默认 5） | `n = {n}`；`n < min`（含 0）加 `block.insufficient`；`null` 显示 `block.not_computed`（没算） |
| `CalcVersion` | `{ version: string }` | `口径 ` + 等宽代码样式的版本号 |
| `MetricValue` | `{ value: number \| null \| undefined; raw?: string \| null; unit?: string; digits?: number; signed?: boolean; percent?: boolean; currency?: boolean; tone?: 'updown' \| 'none' }`（`digits` 默认 2，`tone` 默认 `none`） | 等宽数字（`tabular-nums`），单位前加半角空格（`12 股`），`percent` 的值是小数（0.032 → `3.2%`，无空格），`signed` 给正数加 `+`；`updown` 时正 `text-up`、负 `text-down`、零不着色；`-0.00` 归一成 `0.00`；`null` / `undefined` / `NaN` 显示 `block.not_computed`；传非空 `raw` 时优先显示原文，不解析或舍入后端 Decimal 字符串，`unit` 仍保留，长值可换行。`currency`（v3.2 spec §7）时 `body` 走 `format.ts` 的 `moneyText`（`raw` 与 `value` 都适用：两位小数、前缀 `$`、负数 `-$12.34`、空仍显示 `block.not_computed`），`$` 前缀替代单位后缀，`tone` 的符号判断不变 |
| `PlanLevels` | `{ low: number \| null; high: number \| null; stop: number \| null; target1: number \| null; shares?: number \| null; lead?: string; sharesLabel?: string }` | 一行标准写法 `入场 $95.10–$97.30 · 止损 $91.40 · T1 $104.70`（v3.2 spec §7：价格是金额，两位小数带 `$` 前缀），有股数时加 ` · 建议 120 股`；`lead`（默认「入场」）换掉区间前的词，`sharesLabel`（默认「建议」，空字符串则只写 `120 股`）换掉股数前的词（区间用 U+2013）；props 是数字，而接口里的价位是字符串（`"95.10"`）：**调用方用 `Number()` 转换**再传（接口不变；无法转成数字的值按缺失处理）。缺的价位写「没算」，四个都缺时是一个 `block.not_computed` 徽标。`components/domain/domain.test.tsx` 钉住的是数字格式（`$` 两位小数、U+2013、缺值写「没算」）和 `lead` / `sharesLabel` 的默认值 |
| `RefLink` | `{ reference: string; onFact?: (key) => void; onCall?: (ref) => void; expanded?: boolean }` | 一条引用的渲染：`fact:` 有 `onFact` 时是调用回调的链接式按钮，否则纯文字；`call:` 有 `onCall`（调用方能展开）时是 `aria-expanded` 按钮，否则纯文字；其余（`know:`、`concept:`、`user:` 等）纯文字。列表外壳与展开的工具调用区域归调用方 |
| `SourceBadge` | `{ source: string; fallback?: boolean }` | 数据来源名（等宽）；`fallback` 时加淡警告底与文字「备源」 |
| `DataBlock` | `{ state; message?; skeleton?: 'row' \| 'block' \| 'table'; onRetry?; retryLabel?: string; page?: boolean; children? }` | 第 5 节五态包装；`degraded` 先 `Alert` 再渲染 `children`，`error` 有 `onRetry` 时加一个按钮（默认「重试」），`page` 撑满内容区（`min-h-[50vh]`） |
| `ErrorBoundary` | `{ resetKey?: string; className?: string; children }` | 子树渲染抛错时只在这一块显示中文说明与「重试」，壳和其余内容照常；`resetKey` 变化（换地址、换调用）自动重试。用在路由内容外与每张工具结果卡外 |
| `PageHeader` | `{ title: string; level?: 1 \| 2 \| 3; meta?: ReactNode; actions?: ReactNode }`（`level` 默认 2） | 标题 + `meta` 次要行 + 右侧一个动作区（`data-slot="page-header-actions"`）。**迁移时每个标题保持原有级别**（测试按 `level` 查标题） |
| `Section` | `{ title?: string; level?: 2 \| 3 \| 4; description?: string; actions?: ReactNode; children: ReactNode }`（`level` 默认 3） | 分段；有标题时是 `aria-labelledby` 命名的 `region`；级别规则同上 |
| `Icon` | `{ name: IconName; size?: 16 \| 20; label?: string }` | `lucide-react` 的薄包装；无 `label` 时 `aria-hidden="true"`，有则 `role="img"` + `aria-label`。`icons.ts` 是显式映射表（逐个从 `lucide-react` 具名 import），**加图标就是在这张表加一行** |

`icons.ts` 现有图标：`calendar-days`、`search`、`clipboard-list`、`database`、`book-open`、`wrench`、`settings`、`activity`、`bell`、`sun-moon`、`x`、`check`、`chevron-down`、`chevron-right`、`info`、`external-link`、`refresh-cw`、`triangle-alert`、`circle-x`、`loader`、`menu`、`panel-left-close`、`panel-left-open`、`eye`、`map`、`toggle-left`、`message-square`、`layout-grid`、`message-circle`、`panel-left`、`wallet`、`trending-up`、`list`、`history`、`clock`、`plus`、`arrow-up-right`、`corner-down-right`。

### 6.2.1 页面组合件（`frontend/src/features/<页面>/`）

每个页面一个目录，只组合通用层与领域层原语；取数走 `api/queries.ts` 的 `use…` 钩子（TanStack Query，一个 GET 接口一个钩子，数据保留到某次写入按 `INVALIDATES` 失效表让它过期），写入走 `api/mutations.ts` 的两步写。接口字段见 `api/types.ts`（线上的字段名；金额与价位是字符串，展示用 `MetricValue` 的 `raw`，不做浮点运算）。所有写入接口先 `confirmed=false` 拿 `preview`，经 `ConfirmDialog` 复述确认后才 `confirmed=true`（A18）。

页面的地址、数据块五态与加载中 / 失败的表现由 `page-states.test.tsx` 逐页检查。

页面里还用到四个领域组件，不在画廊里（画廊只展示 6.1、6.2 两张表的组件），放在 `components/domain/`：

| 组件 | props | 职责 |
| --- | --- | --- |
| `PageCard` | `{ title: string; tag?: string; actions?: ReactNode; children }` | 完整视图的通用卡片外壳：标题、次要标记、标题行操作与正文；区域以标题命名 |
| `QueryBlock` | `{ query; emptyMessage: string; skeleton?: 'row' \| 'block' \| 'table'; children }` | 把一个 TanStack Query 的结果接到 `DataBlock`：未回时加载中，失败时给中文原因与重试，「还没有运行记录」与 `data === null` 映射 `empty` |
| `Markdown` | `{ source: string }` | 简报 Markdown 解析成块结构（标题 / 段落 / `-` 列表 / 表格 / `**粗体**`，不认识的行按段落）再渲染；不输出 HTML 字符串 |
| `TonePill` | `{ tone; text: string; title?: string }` | 文字来自接口（`trend_text`、信号 `text`、`outcome_text`）的状态药丸，页面不另存词表、只定语气；页面自己拥有词表的状态仍用 `StatusPill`，两者共用 `tone-style.ts` |

| 目录与组合件 | 职责 |
| --- | --- |
| `today/TodayPage`、`TodayActions`、`AccountStrip` | 今日：简报按小节渲染成文字卡片，右侧是始终最新的账户与所选日期的行情；日期选择器在页头；今日操作卡按最新 / 历史切换，空列表写「今天没有需要操作的事项」，`stop_hit_unresolved` 排第一（排序在 `lib/action-order.ts`，与仪表面板共用）；「确认已挂单」两步确认，卖出类动作带「记成交」；账户条显示现金、总资产与两个盈亏，带「记出入金」「对账」 |
| `plans/PlansPage`、`PlanCard`、`PlanDetail`、`PlanTargets`、`PlanReference` | 计划与持仓：持仓、待入场、已结束（折叠）三组，空组走 `DataBlock` 的 `empty` 态；计划卡显示状态、价位（`PlanLevels`）、三个目标位（已到的标「已到」）、下一个交易日的操作；展开读 `GET /api/plans/{id}` 看变化记录；地址里的 id 自动展开；历史参照（`PlanReference`）写明回测的分组层级、截止日与样本数 |
| `account/AccountPage`、`AccountMetrics`、`AccountPositions` | 账户：概览（含仓位占比与上限，`exposure.pct` 为 null 时写「—」）、持仓、成交 / 出入金 / 对账流水（显示更多最高 100 条）；对话里的账户快照卡复用 `AccountMetrics` 与 `AccountPositions` |
| `market/MarketPage`、`MarketCard` | 行情：`MarketCard` 有 `brief`（简报旁）、`full`（行情页：板块 ETF 全表、宏观、关注的标的）与 `pane`（侧览：三行区制与全部 ETF）三种形态 |
| `watch/WatchPage`、`WatchList`、`CheckupCard`、`SignalStats`、`PastSignals` | 关注：名单（「关注名单 · N / 30」，每只一行：代码、行业、趋势、信号、离最近关键价位的距离，链到 `#watch/{TICKER}`）、单只体检（结论与理由、关键价位、买入计划、背景、信号计分）、信号计分表（不足样本线写「样本不足」）与这只股票自己的历史信号（只陈述，不给胜率）；词与语气取自接口的 `*_text` 字段（`lib/watch-tone.ts`），页面不另存词表 |
| `retrospect/RetrospectPage`、`WeeklySection`、`RulesSection`、`text.ts` | 复盘：周汇总、每份已结束计划一行的执行复盘、规则检验（小组不给数字）；一个请求读全部 |
| `jobs/JobsPage`、`RunStatus` | 定时任务：计划表与运行记录；`RunStatus` 显示一次运行对应的简报状态 |
| `settings/SettingsSheet`、`SettingsView` | 设置：运行时 / 提供方 / 模型，选项来自 `GET /api/settings/options`，每项可在 `Select` 与自由输入间切换；保存 `PUT /api/settings`，错误用 toast 显示原因 |
| `writes/TradeForm`、`CashFlowForm`、`ReconcileForm`、`VoidDialog`、`PlanActions`、`FormDialog`、`WriteButtons`、`inputs.tsx` | 写入表单（挂载即打开，每次打开重新开始）：预填、失败保留草稿与 `request_id`、表单内 `Alert` 显示原因、提交中按钮 `busy`；`VoidDialog` 作废一条成交或出入金（记录保留并标记）；`PlanActions` 是确认止损单、调高止损、取消计划 |

`lib/` 里与页面相关的纯函数：`format.ts`（`fmtBeijing`、`moneyText` 等）、`markdown.ts`（简报 Markdown 解析成块结构，只产出块，不产出 HTML 字符串）、`status.ts`（状态词汇表）、`router.ts`、`theme.ts`、`media.ts`、`backtest-text.ts`、`data.ts`。

### 6.2.2 工作台壳与取数（`frontend/src/shell/`、`api/`、`lib/`）

| 组件 / 模块 | 职责 |
| --- | --- |
| `shell/Shell.tsx` | 三栏与响应式 `Sheet`：左栏、中心（页面路由的内容）、右侧侧览；不取业务数据 |
| `shell/LeftRail.tsx`、`SegmentSwitch.tsx`、`QuickEntries.tsx`、`ChatList.tsx` | 左栏宽度与折叠；快捷入口 / 对话分段（`aria-pressed`，折叠时竖排图标）；快捷入口是今日、账户、行情、计划与持仓、关注（角标是信号数，图标 `eye`）、复盘、定时任务的 hash 链接与 `aria-current`（折叠时角标改圆点）；对话列表按 `last_message_at` 的北京日期分今天 / 本周（周一起）/ 更早，无标题写「新对话」 |
| `shell/TopBar.tsx` | 标题、数据时点与图标面板开关；无运行时写「还没有运行记录」 |
| `shell/Drawer.tsx`、`panes.tsx`、`DashboardPane.tsx`、`MarketPane.tsx`、`JobsPane.tsx`、`ToolsPane.tsx`、`tool-catalog.ts` | 侧览容器（关闭时 `hidden`）与四个面板：仪表（今日操作 / 账户 / 持仓与计划 / 今日信号 / 市场温度，今日信号取自 `GET /api/today` 的 `signals`，链到 `#watch/{TICKER}`）、行情、定时任务（最近 4 次与下次北京时间、当前纽约日历周的周报）、只读的工具目录（`tool-catalog.ts` 按四组列出对话可调用的工具、中文说明与写入类型，不提供搜索或发起动作） |
| `shell/layout.ts` | 用户的布局选择（存储键与旧 `web/` 相同）：`ws.nav.collapsed`、`ws.nav.segment`（`quick` / `chats`）、`ws.drawer`（`dash` / `market` / `jobs` / `tools` / `closed`）；存储禁用时仍可用 |
| `lib/router.ts` | `parseHash(hash): Route`、`hrefOf(route)`：对话 / 页面 / 画廊；plans 可带数字 id、watch 可带股票代码；未知地址回空对话；`#_ui` 是开发画廊 |
| `api/client.ts`、`errors.ts` | `fetch` 封装；把 `{"error": "code: 说明"}` 的中文部分取出来，错误一律中文映射后展示 |
| `api/queries.ts` | 每个 GET 一个钩子；`INVALIDATES`（写入种类 → 过期的查询键）与 `invalidateAfter`；数据保留旧值直至新结果抵达 |
| `api/mutations.ts` | `useTwoStepWrite`：预览 → 确认 → 写入；同一份输入重试沿用原 `request_id`，改了输入换新的 |
| `api/sse.ts` | 对话流的 SSE 读取：任意字节分片解析，取消时主动结束等待中的 reader，读取返回后与 EOF 刷新前重查中止 |

页面只请求同源的 `/api/*`；取数只经 `api/client.ts`，不新加直连。

### 6.2.3 工具结果卡（`frontend/src/features/chat/`、`features/account/` 等）

对话里每次工具调用的结果按工具名渲染成一张卡，动作与页面上的一致。

| 模块 | 职责 |
| --- | --- |
| `chat/ToolCard.tsx` | 一次工具调用在各种状态下的外观：运行中、已完成但无 ref、被中断、有结果；历史里的卡进入视口才请求结果（`useToolCall`）；失败可重试且不妨碍文字；空 ref 显示「调用已完成，结果不可追溯」一类说明 |
| `chat/ResultCards.tsx`（`ResultCard`） | 每种工具结果一种卡（行情、计划快照、账户、价位、成交、议程、日线表、通用键值卡等）；未知工具回退通用卡；渲染的是调用时的快照，动作跳到对象页读取现状 |
| `chat/CallFrame.tsx` | 卡片外框：标题、写入徽标（已写入 / 待确认 / 重放）、来源行、中文错误、空列表与 null 的说明 |
| `chat/labels.ts` | 工具的中文标题与接口字段的中文名 |
| `chat/invalidations.ts` | 写类工具让哪些页面查询过期（键与页面写入的 `INVALIDATES` 相同）；`isMutatingTool`、`writeStatus`（实际错误无徽标、`write: false` 为待确认、`replay: true` 为重放） |
| `chat/BringButton.tsx`、`chat/actions.ts` | 「带进对话」与「就这个继续问」：浏览器事件 `workbench:bring` 带一个上下文芯片；页面写入完成后用 `workbench:action` 把一句真实概述追加到屏幕上的对话里 |

动作只有 `confirmed=true` 成功后才失效相关查询并报告一次；复用表单自己的 toast，不重复提示；完成文案只写「已记录成交」「已记录出入金」「已记录对账」等真实概述，不把可能已被编辑的预填值冒充成交结果。

### 6.2.4 对话（`frontend/src/features/chat/`）

| 组件 / 模块 | 职责 |
| --- | --- |
| `ChatPage`、`ChatPanel` | 对话页：屏幕上的这一场对话，或开第一场的入口；`ChatPanel` 按对话保存消息与回合，输入框在下方；对话常驻、仅隐藏，切页面与切对话不取消已开始的 SSE，一轮结束后仍在原对话展示 |
| `store.ts`、`useChatTurn.ts` | 本次访问的对话状态（正在回答的回合、输入框里的内容、提示行）；挂在路由之外，切到别的页面回答照常到达；`Turn` / `Block` 按文字与工具事件的顺序排 |
| `ChatTurns`、`ToolCalls` | 回合：问题带上下文芯片，回答按事件顺序给出文字与工具卡；历史卡在文字之前；文字保持纯文本与换行；`call:N` 经 `RefLink` 滚动到本回合的卡片并暂时高亮 |
| `ChatComposer`、`QuickPrompts`、`ChatEmpty` | 输入区：上下文芯片、五句固定快捷提问（都直接发送）、输入框、发送与取消；无对话时的说明与新建入口 |
| `ContextChips`、`context.ts` | ticker / 计划两种芯片（`[TICKER · 计划 #id] ` 前缀，固定空格分隔，只有开头连续的合法格式会还原）；发送清空，可移除，普通方括号保留原文 |

对话正文与输入限宽 760px（消息滚动区撑满中间区域，滚动条在中间区域右缘，不压在正文列上），正文 13px / 1.55，助手保持纯文本；简报仍用 Markdown。`Cmd/Ctrl+K` 在任意页面切回最近对话并聚焦输入。

开发画廊（`routes/UiGallery.tsx`）另有「视图卡片」与「壳」两段；画廊仍只在开发包启用。

### 6.3 已知取舍

- **`DataTable` 宽表在容器内滚动，放得下才让表头吸顶。** 容器 `overflow` 一旦不是 `visible`，`sticky` 就只在容器内生效、贴不到视口顶部；而容器是 `visible` 时，比可用宽度还宽的表会经由一串 grid 祖先（`min-width: auto`）把整页撑出横向滚动（v2.10 验收在「今日」计划表 1024–1280px 下复现）。所以 `sticky`（默认）的表用 `ResizeObserver` 和窗口 `resize` 测量：先临时把容器设成 `overflow-x: auto`，看表格宽度是否不超过容器；放得下时容器为 `max-lg:overflow-x-auto lg:overflow-visible`（≥ 1024px 表头吸顶），放不下时一律 `overflow-x-auto`（在容器内横向滚动，表头不吸顶）。`<table>` 上的 `data-fits` 记录测量结果；测量前、没有 `ResizeObserver`（jsdom）时和 `sticky={false}` 的表都按放不下处理，在任何宽度都在容器内滚动。放在 `Card` 里的表即使放得下也在卡片内滚动（`lg:in-data-[slot=card]:overflow-x-auto`）：`Card` 自带 `overflow-hidden`（圆角裁切），粘性表头在卡片里本来就贴不到视口。
- **`RefLink` 的动作类引用**（`fact:` / `call:`）是 `Button variant="link"`，用 `text-[length:inherit]` 继承所在文字的字号并允许选中文字。`know:` / `concept:` 原来链到知识页与概念卡，两者已随 v2 移除，现在是纯文字。
- **`StatusPill` 的文字不着状态色**，原因见第 2 节要点：淡底上的同色文字在浅色主题下对比度不足 AA。
- **卡片视图里的长状态标签换行。** `Badge` 默认不换行（表格列宽按内容算，允许换行会把中文标签挤成一字一行）；`DataTable` 的 `cards="narrow"` 卡片里，徽标改为可换行、最宽到单元格宽度、圆角 10px（单行时仍是胶囊形），所以「Agent 未给出计划：模型调用失败，以下为规则基线」这样的长标签在 375px 下折成两行，不撑出屏幕。其他窄屏场景里放长标签，要自己给容器留宽度或换写法。
- **`CutoffTime` 的相对时间用原生 `title`**，不用 `Tooltip`（不依赖 Provider，任何地方可用）。`VersionChip` 的 `reference` 同理。

## 7. 交互规范

- **动作**：一个页头或一段至多一个 `primary` 按钮；不可逆动作（作废、断开、归档、撤回等）必须经 `ConfirmDialog`，确认按钮写动作名不写「确定」。不使用原生 `confirm` / `alert` / `prompt`。
- **提交与幂等**（沿用 `request_id` 规则）：提交中按钮 `busy`（并在处理函数里加重入保护，进行中再点不重复提交）、表单只读；失败保留草稿与 `request_id` 并在表单内 `Alert` 显示原因；成功后 `notify.success`。
- **轮询**（长任务）：进行中显示 `running` 徽标与已等待时间；超时给出明确文案，不自动无限重试。
- **链接与按钮**：导航用 `<a href="#…">`（可中键打开、可复制），动作用 `<button>`（即 `Button`）；二者视觉不同（链接下划线，按钮无下划线）。
- **键盘**：所有可交互元素 `focus-visible` 显示 `--ring` 焦点圈；`Esc` 关闭最上层浮层；表格行展开可用 `Enter`。由页面自己打开的 `Sheet` / 对话框（不是 `Dialog.Trigger`）在打开时记下 `document.activeElement`，并在 `onCloseAutoFocus` 里把焦点还给它；`ConfirmDialog` 自带初始焦点（取消）与关闭后回到打开前元素。
- **表单**：标签在上；错误在字段下且 `aria-describedby`；数字字段 `inputmode="decimal"`、右对齐；日期时间字段注明时区。
- **表格**：数字列右对齐等宽；文本列左对齐；状态列用 `StatusPill`；表头可带工具提示；超过 50 行的表分页或「显示更多」（接口已有 `total`）；已结束 / 作废 / 被取代的行置灰（`muted`），不删不隐藏。
- **深浅色**：切换即时生效（图表重绘），所有颜色经令牌；`lib/theme.ts` 的 `getTheme()` / `toggleTheme()` / `onThemeChange()`。
- **安全**：不使用 `dangerouslySetInnerHTML`，不得为了样式引入。
- **文案**：错误原因一律中文映射，不显示英文码；相对时间只作工具提示，正文写绝对时间。

## 8. 图标与图表

- 图标只用 `lucide-react`，通过 `Icon` 组件；`icons.ts` 的映射表里仍有 v2 导航用过的图标，画廊「图标」段全部展示。不再出现 emoji（守护检查）。
- **图表组件已随 v2 移除**（ECharts 与 lightweight-charts 的封装 `lib/charts/` 连同两个依赖都已删除）。下面的规则保留，供以后重建图表时沿用：
  - 图表颜色在挂载与主题切换时从令牌（`--foreground`、`--muted-foreground`、`--border`、`--chart-*`）读成十六进制的主题对象，主题切换时销毁重建；系列色按来源角色（规则 / 自定 / Agent）而不是序号；图表背景用 `card`。
  - K 线：涨跌用 `--up` / `--down`；标记与价位线按 `--chart-rule` / `--chart-own` / `--chart-agent`；作废计划用 `--chart-fill` 淡显；代码里不写十六进制。候选标记（买入 / 卖出箭头、观察圆点）不带计划来源，统一用规则色 `--chart-rule`，方向靠形状；成交标记 B / S 用 `--up` / `--down`；价位线按计划来源三色。lightweight-charts 的线条描边直接认 `#rrggbbaa`，所以 `--chart-fill` 的透明度对作废计划的价位线有效。
- 图表旁必有文字说明口径与时点（`CalcVersion` + `CutoffTime`）。
- 分界标记（markLine）用线型区分种类：虚线 dashed、实线 solid、点线 dotted，不能只靠颜色区别。

## 9. 文案

沿用现状并写进标准：全角标点，「」作引号，中西文与数字之间半角空格，单位紧跟数字（`12 股`、`-3.2%`），时间 `fmtBeijing`（输出末尾带「北京」），版本 `第 k 版`，口径名用等宽字体（`CalcVersion`）。

---

## 10. 怎么改这份标准

| 要做的事 | 步骤 |
| --- | --- |
| 加一个状态值 | 第 4 节「维护 `lib/status.ts`」 |
| 加一个图标 | 在 `frontend/src/components/domain/icons.ts` 加 import 与映射一行，画廊「图标」段自动出现 |
| 改令牌取值 | 改 `frontend/src/styles/tokens.css` 两套（浅 / 深）；`tokens.test.ts` 会检查两套令牌集合一致、十六进制、AA 对比度；本文第 2 节取值表同步 |
| 加一个通用 / 领域组件 | 先查本文第 6 节有没有；没有再加，补 `*.test.tsx`、画廊一段、本文第 6 节一行，同一个提交 |
| 加一个工具视图 | 在 `features/chat/ResultCards.tsx` 加这个工具的卡、在 `features/chat/labels.ts` 补中文、在 `features/chat/invalidations.ts` 登记它写什么；在 `shell/tool-catalog.ts` 补分组、写入类型与说明；快照卡用 `CallFrame` 保留真实调用信息，复用确认写入流程；补 `backend/testdata` 里的共享夹具与渲染测试、画廊与本文第 6 节 |
| 加一个页面 | 只组合第 6 节的原语；数据块用 `DataBlock`，状态用 `StatusPill`，缺值写「没算」；跑 `frontend/src/design-guards.test.ts` |

相关：设计依据见 [v2.10 spec](specs/2026-10-30-v2.10-design-system-and-ui-refactor-design.md)，实施步骤见 [v2.10 plan](plans/2026-10-30-v2.10-design-system-and-ui-refactor.md)。
