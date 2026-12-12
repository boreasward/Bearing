# Investment Assistant

美股投研助手。目标是让入口变成 agent：每天一份简报回答「最近行情适合交易什么」，落到个股，之后可以在同一个工作区对话追问。

不接券商，不自动下单。所有规则都**未经验证**，系统输出的价位和仓位只是你所设规则的算术结果，不构成投资建议。

后端是 Go（按领域拆成多个服务），页面是 React + TypeScript；v4 已合并入 `main` 并于 **2026-12-12 正式上线生产**——运行在 Google Cloud VM（原生 Linux amd64 二进制 + **PM2** 托管 6 个常驻服务，`ia-gateway` 直接托管 `frontend/dist`，宿主机系统级 `systemd` 定时器触发每日任务，经 Tailscale 内网由 `personal-vps` Nginx 提供 HTTPS/SSE 反代，详见 [deploy/pm2/README.md](deploy/pm2/README.md) 与 [切换与上线记录](docs/operations/go-cutover.md)）。日常生产发版通过本地交叉编译 + `rsync` 同步产物（不上传源码），使用项目内 skill `.agents/skills/push-ia-prod/SKILL.md`。旧系统（v2）已在 2026-11-06 移除，文档归档在 [docs/archive/v2/](docs/archive/v2/)，只读。各版变更见 [CHANGELOG](CHANGELOG.md)。

## 现在能做什么

- **每日任务**：`ia daily run` 一条命令做五件事——采集八族数据、给关注名单与持仓做体检并记信号、复查计划与持仓（宿主计算，含止损纪律）、发草稿、跑简报会话并推送 Discord；`ia daily settings` 管运行时与模型。生产由 GCP VM 宿主机 `systemd` 定时触发（配合 PM2 托管的常驻服务，见 [deploy/pm2](deploy/pm2/README.md)），本机也提供 LaunchAgent / 用户级 systemd 模板（见 [deploy](deploy/README.md)）。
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
