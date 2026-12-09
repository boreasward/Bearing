# T11 部署模板验证记录

日期：2026-12-09。全部命令在 worktree 根目录执行；没有安装、加载或重启任何服务。

| 项 | 命令 | 结果 |
| --- | --- | --- |
| plist 模板（AC-53） | `plutil -lint deploy/launchd/*.plist` | 7 个全部 OK |
| 渲染结果（AC-52、53） | `deploy/render.sh --repo "$PWD" --home "$PWD/.local/fake-home"` 后 `plutil -lint .local/deploy/launchd/*.plist` | 生成 15 个文件，7 个 plist 全部 OK |
| 拒绝写 LaunchAgents（AC-52） | `deploy/render.sh --repo "$PWD" --home "$HOME" --out "$HOME/Library/LaunchAgents"` | 退出 2，拒绝；该目录下没有新增文件。链接、大小写、尚不存在的子目录等情形在 `TestRenderTemplates` 里用临时 HOME 覆盖 |
| 模板内容（AC-47、48、49） | `cd backend && go test ./scripts/ -run 'Render\|Templates\|Systemd\|Compose'` | 5 个测试通过 |
| 网关无上游（AC-48） | `go test ./internal/gateway/ ./internal/platform/config/` | 通过 |
| 镜像里的 Go 构建步骤 | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o ../.local/linux-build/ ./cmd/...` | 7 个二进制构建成功 |
| `docker build`（AC-50） | `docker build -t ia-go:p5 .` | **未通过验证**：`failed to connect to the docker API at unix:///var/run/docker.sock` |
| `docker compose config`（AC-50） | `docker compose -f deploy/docker-compose.yml config` | **未执行**：本机 `docker` 没有 compose 插件（`unknown shorthand flag: 'f'`），也没有 `docker-compose` |
| `systemd-analyze`（AC-49） | — | **未执行**：macOS 上没有 systemd |

## 为什么没有做 docker 验证

本机装了 `docker` 命令行和 `colima`，但没有在运行的守护进程。启动 `colima` 要创建虚拟机并写入用户目录，超出本次运行允许写入的范围，所以没有启动。

代替做了的检查：compose 文件按 YAML 解析（锚点与合并键展开后）断言服务清单、命令、网络模式与地址（`TestComposeFile`）；镜像里的 Go 构建命令在本机交叉编译通过；前端构建只依赖 `frontend/` 下的文件。**镜像能否构建成功、运行层是否齐全还没有实测**，需要在有守护进程的机器上执行：

```bash
docker compose -f deploy/docker-compose.yml build
IA_ENV_FILE=<一个空文件> docker compose -f deploy/docker-compose.yml --profile daily config
```
