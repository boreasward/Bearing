# Python 版部署文件（第 6 期删除）

切换到 Go 版之后、第 6 期删掉 Python 代码之前，回滚时用这里的文件。

| 文件 | 原位置 |
| --- | --- |
| `Dockerfile` | 仓库根 `Dockerfile` |
| `docker-compose.yml` | `deploy/docker-compose.yml` |
| `investment-daily.service`、`investment-daily.timer` | `deploy/` |

`pi-wrapper.sh` 两版镜像都用，仍在 `deploy/`。

## 从新位置使用

```bash
docker build -f deploy/legacy-python/Dockerfile -t investment-assistant:local .
```

`docker-compose.yml` 沿用服务器上「compose 文件旁边有一个 `src/` 仓库检出」的布局，只多了一行 `dockerfile: deploy/legacy-python/Dockerfile`。

**更新服务器上的 `src/` 之前要先换掉旧的 compose 文件**：旧文件没有这一行，会用仓库根的 `Dockerfile`，而它现在构建的是 Go 版。

`investment-daily.timer` 里的 `Timezone=Asia/Shanghai` 不是 systemd 认得的键（会被忽略），实际按服务器本地时区触发；服务器时区是 `Asia/Shanghai` 时没有差别。文件按原样保留。

macOS 上现行的 `scripts/launchd/local.investment-assistant.daily.plist.example`、`scripts/start_local.py`、`start.command` 没有移动（Python 测试在读它们）。
