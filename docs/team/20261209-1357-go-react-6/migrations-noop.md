# T6 迁移文件搬家：空操作与新库演练（AC-22、AC-24、AC-26）

2026-12-09，运行 `20261209-1357-go-react-6`，T6。全部在本机共用的一次性服务器（`127.0.0.1:55433`，用户 `test`）上做，库名 `p6_mig_old`、`p6_mig_new`，用完已 `dropdb`；没有连真实库，没有读写主检出的 `.env`。Python 删除之前（T11 之前）做。

## 搬迁本身（AC-22）

`git mv migrations backend/migrations`：41 个文件（001 – 041）。

```
git diff -M --cached --summary -- migrations backend/migrations | grep -vc '100%'   # 0：全部是 100% 重命名
git diff -M --cached --stat   -- migrations backend/migrations | tail -1            # 41 files changed, 0 insertions(+), 0 deletions(-)
```

文件名与内容逐字节不变；`schema_migrations` 的记法不变（记文件名）。

## AC-26：旧路径迁到最新，再用新路径 `ia migrate` 是空操作

1. 在 `.local/legacy-68e8a440` 建临时 worktree：`git worktree add --detach .local/legacy-68e8a440 68e8a440`；`createdb p6_mig_old`。
2. 在 legacy worktree 里用主检出 `.venv` 的 Python（只执行，没有安装任何东西）、只给数据库地址，由 Python 迁到最新：

   ```
   cd .local/legacy-68e8a440
   INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p6_mig_old PYTHONPATH=. \
     /Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python -m investment_assistant.migrate
   ```

   输出 `{"applied": ["001_market_signals.sql", … "041_v3_6_backtest.sql"], "count": 41}`（空库，没有 v2 表数据，不触发 033 的确认拒绝）。
3. 记下 `psql -Atc "SELECT * FROM schema_migrations ORDER BY 1"`（41 行，含 `applied_at`）与 `pg_dump --schema-only`（2482 行）。
4. 新路径：`cd backend && go build -o ../.local/mig/ia ./cmd/ia`，`INVESTMENT_ASSISTANT_DATABASE_URL=…/p6_mig_old ../.local/mig/ia migrate`，输出：

   ```
   {"applied":[],"count":0}
   ```

5. 再取一次 `schema_migrations` 与 `pg_dump --schema-only`，逐一比对：

| 比对 | 结果 |
| --- | --- |
| `schema_migrations` 行数 | 41 → 41 |
| `schema_migrations` 每行内容（文件名与 `applied_at`） | `diff` 无差异（md5 相同） |
| `pg_dump --schema-only` | 除 pg_dump 17 每次随机生成的 `\restrict <token>` / `\unrestrict <token>` 两行外无差异（滤掉这两行后 `diff` 为空） |
| 新增版本 | 无 |

结论：对已迁移的库，搬家后的 `ia migrate` 是空操作。

## AC-24：空库上只用新路径

`createdb p6_mig_new`，只跑 `ia migrate`（新路径）：`count = 41`，第一个 `001_market_signals.sql`，最后一个 `041_v3_6_backtest.sql`；版本列表与旧路径迁出的库逐行相同；`pg_dump --schema-only` 滤掉 `\restrict` 两行后与旧路径迁出的库无差异。

## 清理

`dropdb p6_mig_old`、`dropdb p6_mig_new`；`git worktree remove --force .local/legacy-68e8a440`（只删本运行自己建在 `.local/` 下的临时 worktree，里面没有未提交的改动；`git worktree list` 里已没有它）。服务器上只剩 `workbench_test_p6`（以及别的运行留下的库，没有动）。

## 其他核对

- 新测试 `internal/platform/config/layout_test.go`：`TestRepoRootLayouts`（仓库布局、容器布局、旧布局被拒、默认迁移目录随之改变）、`TestRepositoryLayout`（`agent/`、`config/`、`docs/knowledge/`、`backend/migrations/` 恰为 001 – 041，根上不再有 `migrations/`）。
- `ia migrate` 的「未备份」拒绝信息指向 `docs/operations/migrations-and-backup.md`（AC-25）：该文件仍在，T12 会把它改写成 Go 版并保留在原路径。
- 容器：Dockerfile 的最后一层改为 `COPY backend/migrations ./backend/migrations`；T1 的 `docker build` 验证过的是旧布局（`/app/migrations`），改后的 Dockerfile 没有再构建一次（需要 colima，留给 T15 收尾核对时按需处理）。
