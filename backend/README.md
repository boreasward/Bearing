# backend（Go，迁移中）

v4 迁移的 Go 后端：gin + gorm，单仓单 module，**按领域拆成多个服务**（每个服务一个进程），逐期取代 `investment_assistant/` 下的各个 Python 入口。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)（服务划分在 §11），第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。

**现状（2026-12-06）**：只有本说明，第 0 期尚未开工。线上仍是 Python 版。

计划中的目录（spec §11.2）：

```text
cmd/gateway/            对外唯一入口：鉴权、静态、按路由表转发（未迁移的转 Python）
cmd/marketdata/         外部数据采集（Yahoo 经 go-yfinance、SEC、FRED、Nasdaq、股票池）
cmd/research/           指标、信号、体检、事实任务、回测、只读视图
cmd/portfolio/          计划、账户、成交、复盘
cmd/agent/              Pi 子进程、MCP 工具面、对话、简报
cmd/scheduler/          每日任务编排与 Discord 通知
cmd/ia/                 运维命令：migrate、yahoo-compare
internal/<服务>/        各服务自己的 handler / service / repository / model
internal/clients/<服务>/ 各服务对外接口的类型与 Go 客户端（服务之间只经它调用）
internal/platform/      config、db（gorm、迁移执行器）、httpx、lock 等共用部分
internal/domain/        纯函数，可被多个服务共用
internal/archtest/      分层与"服务之间不互相导入"的检查
OWNERSHIP.md            每张表归哪个服务写
```

库结构只由仓库根目录 `migrations/*.sql` 定义，只有 `ia migrate` 改库结构，不用 gorm AutoMigrate。
