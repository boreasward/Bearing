# frontend（React + TypeScript）

v4 迁移的前端（取代了 Svelte 的 `web/`，后者已在第 6 期删除）。前后端分离：单独构建，只经 `/api` 与 Go 后端的 [gateway](../backend/README.md) 通信。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)，第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。

**现状**：原 `web/` 的全部页面、写操作、设置面板与对话都有 React 版，由 `gateway` 托管；第 0 – 6 期已完成，待用户验收与切换（线上在切换前仍是 Python 与 Svelte 版，见[切换手册](../docs/operations/go-cutover.md)）。

技术栈（spec §4.2）：Vite、React 19、TypeScript、Tailwind v4、shadcn/ui、TanStack Query、react-router（hash 路由）、lucide-react、sonner、Vitest + Testing Library。

## 命令

需要 Node 22 或更新版本。

```bash
cd frontend
npm ci
npm run dev       # 开发服务器；/api 与 /healthz 代理到 gateway（127.0.0.1:8790）
npm test          # Vitest
npm run build     # 类型检查后构建到 dist/，由 gateway 托管
```

```mermaid
flowchart LR
  B[浏览器] -->|开发| V[Vite dev server]
  V -->|/api · /healthz| G[gateway :8790]
  B -->|生产| G
  G -->|/ 与 /assets/| D[frontend/dist]
  G -->|"账户、计划与研究"| GO["portfolio :8793 · research :8792"]
  G -->|"简报 · 对话 · 设置"| AG[agent :8794]
```

## 目录

```text
src/main.tsx  App.tsx      入口、QueryClient、hash 路由与页面分发
src/shell/                 三栏工作台：左栏、顶栏、侧览，<1024px 时改抽屉
src/features/<页面>/       每个页面一个目录
src/api/                   client.ts（fetch）、types.ts、queries.ts（读与写后失效表）、mutations.ts（两步写）、errors.ts、sse.ts
src/lib/                   router.ts、theme.ts、utils.ts（cn）、format.ts、markdown.ts、status.ts（状态词汇）、media.ts
src/components/ui/         通用层：shadcn/ui 组件（components.json 指向这里）
src/components/domain/     领域层：StatusPill、DataBlock、DataTable、ConfirmDialog 等
src/routes/                UiGallery.tsx 组件画廊
src/styles/                tokens.css、app.css
src/test/                  测试初始化、契约快照夹具（fixtures.ts）与设计守护规则
src/design-guards.test.ts  设计守护
src/page-states.test.tsx   每个页面与右侧面板的数据块：请求未回时显示加载中，返回 500 时给出原因与重试
```

## 历史：从 `web/` 移植的部分

`web/` 已在第 6 期删除（最后版本在提交 `68e8a440`），下表记录当初哪些文件是照搬的，只作来历说明。

| 这里 | 来源 | 约定 |
| --- | --- | --- |
| `src/styles/tokens.css` | `web/src/styles/tokens.css` | 逐字节相同 |
| `src/styles/app.css` | `web/src/styles/app.css` | 整份照搬（其中没有 Svelte 专有内容） |
| `src/api/client.ts` | `web/src/lib/api.ts` | 逻辑不改 |
| `src/api/sse.ts` 与测试 | `web/src/lib/chat/sse.ts` | 逻辑与用例不改 |
| `src/lib/theme.ts` | `web/src/lib/theme.ts` | `applyTheme` / `toggleTheme` / `getTheme` / `onThemeChange`，存储键 `theme` |
| `src/lib/format.ts` 与测试 | `web/src/lib/format.ts` | 逻辑与用例不改 |
| `src/lib/router.ts`、`markdown.ts` 与测试 | `web/src/lib/router.ts`、`home/markdown.ts` | 逻辑与用例不改，地址形状与旧页面一致 |
| `src/lib/status.ts` | `web/src/lib/ui/domain/status.ts` | 词汇表逐项相同 |
| `src/components/{ui,domain}/` | `web/src/lib/ui/` | 组件清单与行为按 [设计标准](../docs/design-system.md) 第 4–6 节 |

## 组件

组件清单、状态词汇与数据块五态以 [设计标准](../docs/design-system.md) 为准，React 版放在 `src/components/ui/` 与 `src/components/domain/`；`src/routes/UiGallery.test.tsx` 核对画廊与第 6.1、6.2 节的清单一一对应。与 Svelte 版的写法差异：

- `RefLink`、`VersionChip` 的 `ref` 属性改名 `reference`（`ref` 是 React 的保留属性）。
- `bind:open` 改为受控的 `open` + `onOpenChange`；snippet 改为 `ReactNode` 或渲染函数。
- 轻提示是 `components/ui/sonner.tsx` 的 `notify` 与 `Toaster`。

## 路由与数据

```mermaid
flowchart LR
  H["地址 #plans/12"] --> P["lib/router.ts parseHash"] --> V["features 页面"]
  V --> Q["api/queries.ts"] --> C["api/client.ts /api/*"]
  V --> M["api/mutations.ts 预览 → 确认"] --> C
  M -->|成功| I["INVALIDATES 失效表"] --> Q
```

页面只请求同源的 `/api/*`，不直连任何服务端口。读到的数据一直保留，直到某次写入按失效表让它过期。同一份输入提交失败后重试沿用原 `request_id`（写入结果丢失时不会重复写），改了输入换新的。

右侧面板与原 `web/` 同为四个：仪表（今日操作、账户、持仓与计划、今日信号、市场温度）、行情、定时任务、工具清单。「带进对话」在仪表与行情两个侧栏。对话里的结果卡与原 `web/` 同样带「就这个继续问」、持仓行的「带进对话」、账户卡的「记出入金」「对账」和计划卡的「记成交」。与原 `web/` 的差异：各页面本身（今日、账户、计划等）上没有「带进对话」「就这个继续问」；页面写操作后对话里的反馈行用该操作的提示语（如「已上调止损」，`web/` 的计划页统一写「已更新计划与持仓」）；主题切换在左栏底部。

## 页面

| 地址 | 页面 | 内容 |
| --- | --- | --- |
| `#today`（可带 `?session=`） | 今日 | 简报分节、今日操作（确认已挂单、记成交）、账户条（记出入金、对账）、行情 |
| `#plans`、`#plans/<id>` | 计划与持仓 | 持仓、待入场、已结束；变化记录与历史参照；记成交、调高止损、取消计划、补录持仓 |
| `#account` | 账户 | 概览、持仓、成交 / 出入金 / 对账流水；记成交、记出入金、对账、作废 |
| `#watch`、`#watch/<TICKER>` | 关注 | 名单、信号计分、单只体检 |
| `#market` | 行情 | 市场温度、板块 ETF、宏观、关注的标的 |
| `#retrospect` | 复盘 | 按周的汇总、执行复盘、规则检验 |
| `#backtest` | 回测 | 运行信息与四张分组表 |
| `#jobs` | 定时任务 | 计划表与运行记录 |
| `#`、`#chat/<id>` | 对话 | 新开对话、流式回答、取消、工具调用卡、快捷提问与上下文标签 |
| `#_ui` | 组件画廊 | 令牌与组件 |

## 写操作与设置

7 个写接口都是两步：表单提交发 `confirmed: false` 取复述，确认对话框里再用同一个 `request_id` 发 `confirmed: true`。失败时表单保留已填内容并给出中文原因；请求进行中按钮禁用，重复点击只发一次。账本里每条有效的成交与出入金可以作废（原 `web/` 里没有这个入口）。

设置面板（左栏底部）打开时读 `GET /api/settings` 与 `/api/settings/options`，三项齐全后 `PUT /api/settings`；成功后关闭并让设置与对话列表重读。两个请求都经 `gateway` 到 Go 的 `agent`，不需要 Python 在运行。

## 对话

```mermaid
flowchart LR
  P["ChatPanel / ChatComposer"] --> S["features/chat/store.ts"]
  S -->|"POST …/messages（SSE）"| G["gateway → agent"]
  G -->|"start · text · tool_start · tool_end · done"| S
  S -->|"写工具成功"| I["invalidations.ts 失效表"] --> Q["页面查询重读"]
```

store 挂在路由之外，切到别的页面回答照常到达。`Cmd/Ctrl+K` 回到对话并聚焦输入框。历史对话里每张工具卡进入可视区才请求结果。写工具返回预览（`write: false`）时不让任何页面过期。


## 设计守护

令牌与用法见 [设计标准](../docs/design-system.md)。`src/design-guards.test.ts` 扫描 `src/`（测试文件与 `src/test/` 除外），规则承自 Svelte 版的设计守护（Python 测试已随 `tests/` 删除）：禁原色与黑白类名、十六进制与 `rgb()/hsl()/oklch()` 颜色、emoji、`<style`、裸 `<button>`（只许在 `components/ui/button.tsx`）、原生对话框、`dangerouslySetInnerHTML`。`components/ui/` 下的 shadcn 组件只受裸 `<button>` 一条约束。

`components/ui/button.tsx` 按 shadcn/ui 的结构写，颜色只用现有令牌（没有 `secondary`、`accent`）。以后用 shadcn CLI 加组件时同样要改成现有令牌，并确认它没有改写 `app.css`。
