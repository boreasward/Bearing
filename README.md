# Investment Assistant

美股投研助手。目标是让入口变成 agent：每天一份简报回答「最近行情适合交易什么」，落到个股，之后可以在同一个工作区对话追问。

不接券商，不自动下单。所有规则都**未经验证**，系统输出的价位和仓位只是你所设规则的算术结果，不构成投资建议。

后端是 Go（按领域拆成多个服务），页面是 React + TypeScript；迁移（v4）的第 0 期至第 6 期都已完成，**待用户验收与切换**——线上跑的仍是 Python 与 Svelte 版，切换前 `main` 上还保留着它们，步骤见[切换手册](docs/operations/go-cutover.md)。旧系统（v2）已在 2026-11-06 移除，它的路线、功能、架构与概念卡文档归档在 [docs/archive/v2/](docs/archive/v2/)，只读。各版变更见 [CHANGELOG](CHANGELOG.md)。

## 现在能做什么

- **每日任务**：`ia daily run` 一条命令做五件事——采集八族数据、给关注名单与持仓做体检并记信号、复查计划与持仓（宿主计算，含止损纪律）、发草稿、跑简报会话并推送 Discord；`ia daily settings` 管运行时与模型。定时触发靠 LaunchAgent / systemd（模板见 [deploy](deploy/README.md)）。
- **MCP 工具面**：`agent mcp` 以 stdio 给模型提供 32 个工具（brief 21 个、chat 32 个，读事实、算与保存计划、记成交与账户、复查结论）。
- **页面与对话**：`gateway` 托管一个页面——今日操作、今日简报、账户、行情、计划与持仓（计划是一条跨天的线）、关注、复盘、回测、定时任务，以及与 agent 的流式对话；页面接口见 [backend/README](backend/README.md)。
- **事实任务**：`ia facts run` 采集并算体检与信号（每日任务的前几步就是它），`ia facts show` 打印草稿；`ia facts backtest-fetch` / `backtest-run` 是手动的回测。

PostgreSQL 是唯一的状态存储；外部数据来自 yfinance（go-yfinance）、SEC EDGAR、FRED。

```mermaid
flowchart LR
  B[浏览器] --> G["gateway :8790"]
  G -->|/ 与 /assets/| D["frontend/dist（React）"]
  G --> R["research :8792"]
  G --> P["portfolio :8793"]
  G --> A["agent :8794"]
  R --> M["marketdata :8791"]
  S["scheduler :8795 / ia daily run"] --> R
  S --> A
```

## 快速开始

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/research ./cmd/portfolio ./cmd/agent ./cmd/scheduler ./cmd/ia && cd ..
```

配置 `.env`、执行迁移、起服务、跑第一次事实任务，见 [上手指南](docs/getting-started.md)。入口：[backend](backend/README.md)、[frontend](frontend/README.md)、[deploy](deploy/README.md)。

## 路线

各步骤与进度见 [docs/roadmap.md](docs/roadmap.md)；设计见 [docs/specs/](docs/specs/)。

## 测试

四套：`cd backend && go vet ./... && go test ./... && go test -tags fakescript ./...`，以及 `cd frontend && npm test && npm run build`；数据库测试要一次性库，命令见[上手指南的测试一节](docs/getting-started.md#测试)。

## 文档

从 [docs/README.md](docs/README.md) 开始：roadmap、spec、plan、运维与设计标准。
