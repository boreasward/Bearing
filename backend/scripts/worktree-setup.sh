#!/usr/bin/env bash
# Worktree 初始化脚本（供 Orca `orca.yaml` scripts.setup 或手工创建 worktree 后执行）。
# 仅在当前 worktree 内补齐本地配置符号链接与 Go / React 开发依赖，不修改 .env，不连接数据库，不启动或改动任何系统服务。
set -euo pipefail

WORKTREE_DIR="${ORCA_WORKTREE_PATH:-$(pwd)}"
WORKTREE_DIR="$(cd "$WORKTREE_DIR" && pwd -P)"

resolve_root() {
  if [[ -n "${ORCA_ROOT_PATH:-}" && -d "${ORCA_ROOT_PATH}" ]]; then
    (cd "$ORCA_ROOT_PATH" && pwd -P)
    return 0
  fi
  local common_dir
  common_dir="$(git -C "$WORKTREE_DIR" rev-parse --git-common-dir 2>/dev/null || true)"
  if [[ -n "$common_dir" ]]; then
    if [[ "$common_dir" != /* ]]; then
      common_dir="$WORKTREE_DIR/$common_dir"
    fi
    (cd "$common_dir/.." && pwd -P)
    return 0
  fi
  printf '%s\n' "$WORKTREE_DIR"
}

ROOT_DIR="$(resolve_root)"
BRANCH="$(git -C "$WORKTREE_DIR" branch --show-current 2>/dev/null || echo 'detached')"

echo "==> Worktree setup: $WORKTREE_DIR (branch: $BRANCH)"
echo "    Main repo root: $ROOT_DIR"

# 1. 若尚未通过 Orca worktree.include 同步，则从主仓库补建只读本地配置软链接
link_local_file() {
  local rel="$1"
  local src="$ROOT_DIR/$rel"
  local dst="$WORKTREE_DIR/$rel"

  if [[ "$ROOT_DIR" == "$WORKTREE_DIR" ]]; then
    return 0
  fi
  if [[ -e "$dst" || -L "$dst" ]]; then
    echo "    [ok] $rel already exists"
    return 0
  fi
  if [[ ! -e "$src" ]]; then
    echo "    [skip] $rel not found in $ROOT_DIR"
    return 0
  fi
  mkdir -p "$(dirname "$dst")"
  ln -s "$src" "$dst"
  echo "    [link] $rel -> $src"
}

link_local_file ".env"
link_local_file "config/local.json"

# 2. 预热 Go 模块依赖（复用本机共享 GOMODCACHE）
if [[ -f "$WORKTREE_DIR/backend/go.mod" ]]; then
  if command -v go >/dev/null 2>&1; then
    echo "==> Downloading Go modules..."
    (cd "$WORKTREE_DIR/backend" && go mod download)
  else
    echo "    [warn] go not found in PATH; skipped go mod download"
  fi
fi

# 3. 安装 React 前端依赖（仅当 node_modules 缺失或 package-lock.json 更新时执行）
if [[ -f "$WORKTREE_DIR/frontend/package.json" ]]; then
  if command -v npm >/dev/null 2>&1; then
    if [[ ! -d "$WORKTREE_DIR/frontend/node_modules" ]] || \
       [[ -f "$WORKTREE_DIR/frontend/package-lock.json" && "$WORKTREE_DIR/frontend/package-lock.json" -nt "$WORKTREE_DIR/frontend/node_modules" ]]; then
      echo "==> Installing frontend dependencies (npm ci)..."
      (cd "$WORKTREE_DIR/frontend" && npm ci --no-audit --no-fund)
    else
      echo "    [ok] frontend/node_modules up to date"
    fi
  else
    echo "    [warn] npm not found in PATH; skipped frontend install"
  fi
fi

echo "==> Worktree ready."
