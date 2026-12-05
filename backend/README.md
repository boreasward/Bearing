# backend（Go，迁移中）

v4 迁移的 Go 后端：gin + gorm，一个可执行文件 `ia`，子命令逐期取代 `investment_assistant/` 下的各个 Python 入口。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)，第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。

**现状（2026-12-05）**：只有本说明，第 0 期尚未开工。线上仍是 Python 版。

计划中的目录（spec §4.1）：

```text
cmd/ia/                 main 与子命令（migrate、server、facts、daily、mcp）
internal/config/        读 .env 与 config/*.json，键名与 Python 一致
internal/platform/      db（gorm、迁移执行器）、httpx（出站抓取）、lock（pi.lock）
internal/model/         gorm 结构体，对应现有表
internal/repository/    gorm 查询
internal/datasource/    yahoo（go-yfinance 封装）、sec、fred、nasdaq、universe
internal/domain/        纯函数：指标、信号、体检、计划、账户、复盘、回测
internal/service/       编排：采集、事实任务、视图、回测、每日任务、对话
internal/handler/       gin handler
internal/router/        路由、中间件、反向代理、静态文件
internal/mcp/           MCP stdio 工具面
internal/runtime/       Pi 子进程
internal/notify/        Discord
```

库结构只由仓库根目录 `migrations/*.sql` 定义，不用 gorm AutoMigrate。
