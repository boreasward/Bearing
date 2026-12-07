# frontend（React + TypeScript，迁移中）

v4 迁移的前端，逐期取代 `web/`（Svelte）。前后端分离：单独构建，只经 `/api` 与 Go 后端的 [gateway](../backend/README.md) 通信。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)，第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。

**现状**：壳、路由、接口层与组件已就位，业务页面在第 1+2 期逐个接上；线上页面仍是 `web/`。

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
  G -->|/api| PY[Python :8787]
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
src/web-parity.test.ts     与 web/ 并存期间：令牌与映射必须一致
```

## 从 `web/` 移植的部分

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

壳与旧页面的差异：左栏没有「新开对话」（对话本期只读）；四个侧览面板只给出完整页面的链接；主题切换在左栏底部。

## 设计守护

令牌与用法见 [设计标准](../docs/design-system.md)。`src/design-guards.test.ts` 扫描 `src/`（测试文件与 `src/test/` 除外），规则与 `tests/test_frontend_design_guards.py` 相同：禁原色与黑白类名、十六进制与 `rgb()/hsl()/oklch()` 颜色、emoji、`<style`、裸 `<button>`（只许在 `components/ui/button.tsx`）、原生对话框、`dangerouslySetInnerHTML`。`components/ui/` 下的 shadcn 组件只受裸 `<button>` 一条约束。

`components/ui/button.tsx` 按 shadcn/ui 的结构写，颜色只用现有令牌（没有 `secondary`、`accent`）。以后用 shadcn CLI 加组件时同样要改成现有令牌，并确认它没有改写 `app.css`。
