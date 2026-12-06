# backend（Go，迁移中）

v4 迁移的 Go 后端：gin + gorm，单仓单 module，**按领域拆成多个服务**（每个服务一个进程），逐期取代 `investment_assistant/` 下的各个 Python 入口。整体方案见 [迁移设计](../docs/specs/2026-12-05-go-react-migration-design.md)（服务划分在 §11），第 0 期的实施步骤见 [plan](../docs/plans/2026-12-05-go-react-migration.md)。线上仍是 Python 版。

## 要求

- Go 1.23。`go.mod` 固定 `go 1.23`；加依赖时带 `GOTOOLCHAIN=local`，避免被依赖抬高版本。

## 目录

```text
cmd/ia/                       运维命令（不常驻）
internal/platform/config/     读进程环境与仓库根 .env
internal/platform/db/         gorm 连接、迁移执行器；dbtest/ 是测试用的临时 schema
```

之后的期次按 spec §11.2 增加 `cmd/<服务>`、`internal/<服务>/{handler,service,repository,model}`、`internal/clients/<服务>`、`internal/domain`。

库结构只由仓库根目录 `migrations/*.sql` 定义，只有 `ia migrate` 改库结构，不用 gorm 的自动建表。金额与价格一律用 `shopspring/decimal`。

## 配置

配置来自进程环境与仓库根目录 `.env`（进程环境优先；文件不写回进程环境）。

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `INVESTMENT_ASSISTANT_DATABASE_URL` | 无 | 数据库地址，`ia migrate` 必需 |
| `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES` | 空 | 设为 `1` 才允许 033 删除有数据的 v2 表 |
| `IA_MIGRATIONS_DIR` | `<仓库根>/migrations` | 迁移目录 |
| `IA_STATIC_DIR` | `<仓库根>/frontend/dist` | 前端构建产物 |
| `IA_SERVER_PORT` | `8790` | 对外端口。**不读 `HERMES_DASHBOARD_PORT`**（那是 Python 服务的） |
| `HERMES_DASHBOARD_HOST` | `127.0.0.1` | 监听地址 |
| `HERMES_DASHBOARD_USER` | `jianjustin` | Basic Auth 用户名 |
| `SERVER_PWD` / `HERMES_DASHBOARD_PASSWORD` | 无 | Basic Auth 密码，前者优先 |
| `HERMES_DASHBOARD_ALLOW_PUBLIC` | 空 | `1` / `true` / `yes` 时允许绑定非回环地址（仍要求有密码） |
| `IA_PYTHON_UPSTREAM` | `http://127.0.0.1:8787` | 尚未迁移的接口转给它 |
| `IA_MARKETDATA_ADDR` | `127.0.0.1:8791` | `marketdata` 监听地址，只能是回环地址 |

仓库根目录是从当前工作目录向上第一个同时含 `migrations/` 与 `backend/` 的目录，所以命令要在仓库内运行。

## `ia migrate`

```bash
cd backend
INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://... go run ./cmd/ia migrate
```

行为与 `python -m investment_assistant.migrate` 一致，两边共用账本表 `schema_migrations`，混着跑不会重复执行：

- 按文件名升序执行未记账的 `*.sql`；**每个文件与它的账本行在一个事务里**，某个文件出错时命令以非 0 退出、错误信息带文件名，该文件不留任何结果，之后的文件不执行。
- `033_drop_v2_tables.sql` 待执行且它要删的表里有数据时，一个文件都不执行；先按 [迁移与备份](../docs/operations/migrations-and-backup.md) 备份，再设 `INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1`。
- 成功时输出 `{"applied":[…],"count":N}`。
- 迁移目录不存在时报错（不会当作「没有待执行的迁移」）。

## 测试

```bash
cd backend
go vet ./... && go test ./...
```

数据库测试只读 `INVESTMENT_ASSISTANT_TEST_DATABASE_URL`（必须是本机 55433 端口的一次性库，起法见 [contracts](../contracts/README.md)），每个测试建一个 `ia_test_<随机>` schema、结束删除；未设该变量时跳过。测试从不使用 `INVESTMENT_ASSISTANT_DATABASE_URL`。
