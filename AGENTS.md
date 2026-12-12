# 项目约定

- **Worktree 隔离开发。** 不直接在 `main` 上开发；新特性与改动统一在项目内 `.worktrees/` 目录下创建独立 worktree 与特性分支进行开发、测试与提交。特性分支命名规范：`feature/{date}-{特性中文名}`（`date` 为创建 worktree 的日期，格式 `YYYY-MM-DD`，如 `feature/2026-12-12-回测图表优化`）；对应 worktree 目录放于 `.worktrees/` 下（已加入 `.gitignore`）。验收通过后合并回 `main`，并及时删除已合并的 worktree 与分支。
- **Orca Worktree 初始化。** 根目录 [orca.yaml](orca.yaml) 已配置 Orca 创建 worktree 时的自动初始化：通过 `worktree.include` 同步 `.env` 与 `config/local.json`，并通过 `scripts.setup` 执行 `backend/scripts/worktree-setup.sh`（自动补链本地配置、拉取 Go 依赖、安装前端依赖）。手工用 `git worktree add` 创建后也可直接运行 `bash backend/scripts/worktree-setup.sh`。
- **文档位置。** 设计 spec 放 `docs/specs/YYYY-MM-DD-<topic>-design.md`，实施 plan 放 `docs/plans/YYYY-MM-DD-<topic>.md`，写成后只增不改；功能、架构与运维文档随代码同一个提交更新。分类与维护规则见 `docs/README.md`。
- **Roadmap 记录。** roadmap 是仓库里的 `docs/roadmap.md`，直接修改。v2 的路线与功能文档已归档到 `docs/archive/v2/`，只读。spec / plan 仍在 `docs/specs/`、`docs/plans/`。

# plan 与执行约定

- **按层合并 Task，不按模块拆。** 实施 plan 把同一层的工作合成一个 Task（例如：迁移与仓储、纯函数层、编排与 API、前端、收尾），每个 Task 只做一轮审查；只有文件不重叠、可并行的部分才单独成 Task。
- **plan 里标出并行关系。** 在「执行顺序与依赖」里明确写出哪些 Task 的文件互不重叠、可以同时做（典型：前端与后端），以及共享的接口文件由谁负责。
- **测试分级。** 每个 Task 只跑与本 Task 相关的测试文件；`go vet ./...`、`go test ./...`（带一次性库变量）、`go test -tags fakescript ./...`、`cd frontend && npm test && npm run build` 几套只在收尾 Task 跑一次。写进 plan 的 Global Constraints。
- **审查一轮。** 每个 Task 派一轮审查，修复后由编排者看 diff 与相关测试确认，不派复审；全量 code review 只在收尾 Task 做一次。
- **子代理分工。** 实现子代理用别名 `sonnet`，审查与设计用 `opus`（Agent 工具只认别名，不认完整模型 id）。若别名子代理报 404 且错误里的模型名是 `ccs-…`，是 cc-switch 把 `ANTHROPIC_DEFAULT_*_MODEL` 重新写进了 `~/.claude/settings.json`，删掉那几行再开新 session。
