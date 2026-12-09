# T1 部署模板验证：docker build（AC-9）

2026-12-09，运行 `20261209-1357-go-react-6`，T1。

## 结论

本机能起 Docker：`colima` 原本没在跑，用 `colima start --cpu 2 --memory 4 --disk 20` 起来后，`docker build -f Dockerfile .` **构建成功**，没有记「从未构建」。

| 项 | 结果 |
| --- | --- |
| 命令 | `docker build --network host -t ia-go-p6-verify:local -f Dockerfile .`（构建上下文 = 仓库根，Dockerfile 为根目录的 Go 版） |
| 退出码 | 0（`Successfully built`） |
| 用时 | 619 秒（前端 `npm ci` + `npm run build`，后端 `go mod download` 与 `go build ./cmd/...` 占大头；构建机直连网络，没有设 `IA_BUILD_PROXY`） |
| 镜像大小 | 365 MB |
| 镜像里的内容 | `/app/backend/bin/{agent,gateway,ia,marketdata,portfolio,research,scheduler}`、`/app/agent`、`/app/config`、`/app/docs`、`/app/frontend`、`/app/migrations`（T6 之后改为 `/app/backend/migrations`） |

## 范围与清理

- 只验证「镜像能构建」，没有 `docker compose up`、没有起容器连库、没有连真实库；检查镜像内容时用 `docker run --rm --entrypoint sh … ls` 一次性容器，用完即删。
- 验证后删掉了镜像 `ia-go-p6-verify:local` 并 `docker image prune -f`，用 `colima stop` 把本运行起的虚拟机停掉，恢复到运行前的状态（colima 未运行）。
- compose 文件本身由 `backend/scripts/deploy_render_test.go` 的 `TestComposeFile` 解析断言（agent 的 `INVESTMENT_ASSISTANT_PI_BIN=/usr/local/bin/pi` 与卷挂载目标一致、`INVESTMENT_ASSISTANT_PI_DIR`、`HOME` 非空，五个 `IA_*_ADDR` 仍在）；没有在容器里实际以 `user: "1000:1001"` 运行 Pi。

## 对应提交里的其他验证

- `TestRenderProxyPerService`：代理按服务注入（R5-D1）。
- `TestSystemdUnits`：`investment-assistant-go-daily.service` 的 `After=` 与 `Wants=` 都含六个服务单元（R5-D7、R5-S3）。
- `TestComposeFile`：compose 的 agent 显式设 Pi 路径与 HOME（R5-D7）。
