# scripts/

| 脚本 | 用途 | 运行 |
|------|------|------|
| `start_local.py` | 本机服务入口：读取仓库 `.env`，只监听 `127.0.0.1`；由根目录 `start.command` 调用，本机 LaunchAgent 登录时启动它 | `./start.command` |
| `pi_precheck/mini_mcp.py`、`pi_precheck/run_checks.py` | v3 开工前核查（spec §10 第 0 步）：无依赖迷你 stdio MCP 服务 + Pi 1.5.0 无人值守可行性十项检查；提供方与模型只经 `--provider/--model` 参数传入，结果见 [docs/operations/pi-unattended.md](../docs/operations/pi-unattended.md) | `.venv/bin/python scripts/pi_precheck/run_checks.py --provider <provider> --model <model-id> [--launchd]` |
| `launchd/local.investment-assistant.daily.plist.example` | 每日任务的 LaunchAgent 模板：替换 `__REPO__`/`__HOME__` 后装入 `~/Library/LaunchAgents/`，周二至周六 11:30 触发 `python -m investment_assistant.daily run` | `cp` 后 `launchctl load ~/Library/LaunchAgents/local.investment-assistant.daily.plist` |
| `launchd/local.investment-assistant.daily.cn.plist.example` | A 股每日任务的 LaunchAgent 模板（v3.4 阶段二，**未安装**，需用户授权）：替换 `__REPO__`/`__HOME__` 后装入 `~/Library/LaunchAgents/`，周一至周五 19:00 触发 `python -m investment_assistant.daily --market cn run`，Label 为 `local.investment-assistant.daily.cn`，与美股的互不影响 | `cp` 后 `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/local.investment-assistant.daily.cn.plist`，见 [docs/operations/daily-run.md](../docs/operations/daily-run.md#a-股-launchagent-的安装r5需用户授权未执行) |

本机服务的启动、重启与日志见 [docs/operations/local-service.md](../docs/operations/local-service.md)。
