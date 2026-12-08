# Python 通过数基线（T1）

记录时间：2026-12-08，开工时（基线提交 `b8f9a84`；三套测试在改任何 Python、`scripts/`、`contracts/` 之前跑完）。收尾时在同一环境重跑，作为 AC-80 的比较对象。

解释器：`/Users/chenjianrui/workspaces/investment-assistant/.venv/bin/python`（只执行、不安装），在本 worktree 根目录运行。

## 离线全量

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL -u INVESTMENT_ASSISTANT_TEST_DATABASE_URL \
  $PY -m pytest -q -p no:cacheprovider
```

结果：**1093 passed, 596 skipped**，0 failed，退出码 0。

## 一次性库全量

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL \
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p4 \
  $PY -m pytest -q -p no:cacheprovider
```

结果：**1652 passed, 37 errors**，0 failed，退出码 1。

37 个 error 全部发生在建夹具阶段：这些测试只接受固定库名 `workbench_test` / `workbench_v321_test`，本运行只允许 `workbench_test_p4` 与自建的 `p4_*`（假设 A9）。

| 文件 | error 数 |
| --- | --- |
| `tests/test_data_adapter_repo.py` | 21 |
| `tests/test_migration_031.py` | 11 |
| `tests/test_repo_031.py` | 3 |
| `tests/test_feature_flags.py` | 2 |

## 对照脚本测试

```bash
env -u INVESTMENT_ASSISTANT_DATABASE_URL \
  INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test_p4 \
  $PY -m pytest -q -p no:cacheprovider scripts/contracts
```

结果：**55 passed**，退出码 0。
