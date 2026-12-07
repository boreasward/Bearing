# Investment Assistant

美股投研助手，v3.1.0 开发中。目标是让入口变成 agent：每天一份简报回答「最近行情适合交易什么」，落到个股，之后可以在同一个工作区对话追问。

不接券商，不自动下单。所有规则都**未经验证**，系统输出的价位和仓位只是你所设规则的算术结果，不构成投资建议。

旧系统（v2）已在 2026-11-06 移除，完整保留在 git 历史里（最后一个含 v2 的提交是 `d082400`）；它的路线、功能、架构与概念卡文档归档在 [docs/archive/v2/](docs/archive/v2/)，只读。各版变更见 [CHANGELOG](CHANGELOG.md)。

## 现在能做什么

- **每日任务**：`python -m investment_assistant.daily run` 一条命令做五件事——采集八族数据、算名单、复查计划与持仓（宿主计算，含止损纪律）、发草稿、跑简报会话并推送 Discord；`daily settings` 管运行时与模型。定时触发靠 LaunchAgent（见运维文档）。
- **MCP 工具面**：`python -m investment_assistant.toolsurface` 以 stdio 给模型提供 31 个工具（brief / chat 两种模式，读事实、算与保存计划、记成交与账户、复查结论）。
- **页面与对话**：`./start.command` 启动的外壳服务托管一个页面——今日操作、今日简报、计划与持仓（计划是一条跨天的线）、账户条，以及与 agent 的流式对话；页面接口见运维文档。
- **事实任务**：`python -m investment_assistant.facts run` 采集与规则名单（每日任务的第 1、2 步就是它），`facts show` 打印草稿。

PostgreSQL 是唯一的状态存储；外部数据来自 yfinance、SEC EDGAR、FRED。

## v4 迁移（进行中）

后端正在迁到 Go（按领域拆成多个服务），页面迁到 React + TypeScript，分七期进行；**线上跑的仍是 Python 与 Svelte 版**。

```mermaid
flowchart LR
  B[浏览器] --> G["gateway :8790（Go）"]
  G -->|/ 与 /assets/| D["frontend/dist（React 空壳）"]
  G -->|/api/*| PY["Python 页面服务 :8787"]
  M["marketdata :8791（Go，只有健康检查）"]
```

第 0 期（地基与闸门，2026-12-06 代码与测试落地）交付了 `ia migrate`、`gateway`、`marketdata` 骨架、React 空壳和 [contracts/](contracts/README.md) 里的对照标准答案。**go-yfinance 对照闸门已通过**：Yahoo 的复权收盘价每次返回都在抖动（现有 Python 链路对自己也对不上），经裁决只有复权收盘价按相对容差 5e-6 比较、其余逐位相等，见 [对照记录](docs/operations/go-yfinance-parity.md)；第 3 期的采集可以开工。入口：[backend](backend/README.md)、[frontend](frontend/README.md)、[迁移设计](docs/specs/2026-12-05-go-react-migration-design.md)。

## 快速开始

```bash
python3 -m venv .venv && .venv/bin/pip install -r requirements.txt
cd web && npm install && npm run build && cd ..
```

配置 `.env`、执行迁移、跑第一次事实任务，见 [上手指南](docs/getting-started.md)。

## 路线

v3 各步骤与进度见 [docs/roadmap.md](docs/roadmap.md)；设计见 [docs/specs/](docs/specs/)。

## 测试

现有系统三套：离线 pytest、一次性库 pytest、前端 `npm test && npm run build`，命令见[上手指南的测试一节](docs/getting-started.md#测试)；v4 的 Go 与 React 测试见[同一指南的 Go 与 React 一节](docs/getting-started.md#go-与-reactv4-迁移中)。

## 文档

从 [docs/README.md](docs/README.md) 开始：roadmap、spec、plan、运维与设计标准。
