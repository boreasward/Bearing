# 第 4 期审查遗留处理记录

## R4-A7：提问以 `-` 开头

查证方式：只读本机已安装 Pi 的发行代码，没有运行 Pi。

- 位置：`~/.pi/agent/install/releases/1.8.0/node_modules/@earendil-works/pi-coding-agent/dist/cli/args.js`，`parseArgs` 循环开头（第 61–72 行）：遇到单独的 `--` 时，其后的参数全部作为位置参数——`@` 开头的进 `fileArgs`，其余进 `messages`——然后结束解析。1.5.2 版同样（第 24 行起）。
- 不加 `--` 时：以单个 `-` 开头的未知参数产生 `Unknown option` 错误并以 1 退出（同文件第 295–297 行）；`--help` 被当成帮助开关。
- 结论：支持。Go 版在提问前加 `--`。Python 版仍是原样（本期不改 `investment_assistant/`）。
- 残留：以 `@` 开头的提问仍会被 Pi 当作文件引用，加不加 `--` 都一样。

测试：`internal/agent/runtime` 的 `TestPiPromptStartingWithDash`、`TestPiArgvAndEnv`。
