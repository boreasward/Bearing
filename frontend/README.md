# frontend（React + TypeScript，迁移中）

v4 迁移的前端，逐期取代 `web/`（Svelte）。前后端分离：单独构建，只经 `/api` 与 Go 后端（`ia server`）通信；开发时 Vite 把 `/api` 代理到 `ia server`，生产时由 `ia server` 托管 `frontend/dist`。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)，第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。

**现状（2026-12-05）**：只有本说明，第 0 期尚未开工。线上页面仍是 `web/`。

技术栈（spec §4.2）：Vite、React 19、TypeScript、Tailwind v4、shadcn/ui、TanStack Query、react-router（hash 路由）、Vitest + Testing Library。令牌取值从 `web/src/styles/tokens.css` 原样搬过来，规则见 [设计标准](../docs/design-system.md)。
