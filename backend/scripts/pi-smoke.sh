#!/usr/bin/env bash
# 真实 Pi 冒烟：简报、对话各一轮。
# **会启动真实 Pi、读写它的专用目录（默认 ~/.pi-ia）并产生模型调用费用：先征得使用者同意再跑。**
#
#   INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_smoke \
#   IA_SMOKE_PROVIDER=<提供方> IA_SMOKE_MODEL=<模型> backend/scripts/pi-smoke.sh [--dry-run] [--live] [brief|chat|all]
#
# 库地址只认进程环境里显式给出的本机 55433 一次性库（先自己建好空库）；脚本迁移它，没有运行记录时灌
# testdata/mcp/seed.sql。portfolio、research、agent、gateway 与 Pi 起的 `agent mcp` 都连这一个库。
# --dry-run 只做检查并打印要做什么。运行时目录默认在 .local/pi-smoke/ 下；本机还有别的 Pi 任务时，先把
# INVESTMENT_ASSISTANT_RUNTIME_BASE 设成它们用的目录，好共用 pi.lock。说明见 docs/operations/go-agent.md。
#
# --live：线上模式。必须在进程环境里显式给出线上服务用的 INVESTMENT_ASSISTANT_RUNTIME_BASE（已存在的目录），
# 冒烟起的 agent 与线上服务用同一把 <目录>/pi.lock：线上有对话或每日任务在跑（锁被占用）时，脚本在编译、
# 连库、启动任何东西之前提示并退出 1，不启动 Pi；冒烟期间线上对话拿到 409，不会在 ~/.pi-ia 上同时起两个 Pi。
# 线上模式下简报的工作目录写在线上的 briefs/<种子交易日>/attempt-N 里。
set -euo pipefail
cd "$(dirname "$0")/.."
root="$(cd .. && pwd)"

fail() {
  echo "pi-smoke.sh: $1" >&2
  exit 1
}

dry=""
live=""
mode=all
for argument in "$@"; do
  case "$argument" in
    --dry-run) dry=1 ;;
    --live) live=1 ;;
    brief | chat | all) mode="$argument" ;;
    *) fail "用法：pi-smoke.sh [--dry-run] [--live] [brief|chat|all]" ;;
  esac
done

# 地址先查，什么都还没编译、没连接、没启动。报错里不带地址，免得把密码打出来。
database="${INVESTMENT_ASSISTANT_DATABASE_URL:-}"
want="postgresql://用户@127.0.0.1:55433/库名"
[ -n "$database" ] || fail "要在进程环境里给一次性库地址 INVESTMENT_ASSISTANT_DATABASE_URL（本机 55433，${want}）"
disposable='^postgres(ql)?://([^@/?#,]*@)?(127\.0\.0\.1|localhost|\[::1\]):55433/[A-Za-z0-9_-]+(\?(sslmode|connect_timeout)=[a-z0-9-]+(&(sslmode|connect_timeout)=[a-z0-9-]+)*)?$'
[[ "$database" =~ $disposable ]] || fail "拒绝运行：只能用本机 55433 的一次性库（${want}）"
# libpq 与 pgx 都认这些变量，能把连接指到别处
unset PGHOST PGHOSTADDR PGPORT PGDATABASE PGUSER PGSERVICE PGSERVICEFILE PGOPTIONS

# --live：线上运行时目录必须由使用者显式给出（不吃默认值），并且 pi.lock 要空闲。只读方式打开探一次
# LOCK_EX|LOCK_NB 立即放开；文件不存在即空闲，不创建、不截断。
lock_note=""
if [ -n "$live" ]; then
  live_base="${INVESTMENT_ASSISTANT_RUNTIME_BASE:-}"
  [ -n "$live_base" ] || fail "--live 要在进程环境里给出线上服务用的 INVESTMENT_ASSISTANT_RUNTIME_BASE（例如 ~/Library/Application Support/investment-assistant）"
  [ -d "$live_base" ] || fail "INVESTMENT_ASSISTANT_RUNTIME_BASE 指向的目录不存在：$live_base"
  command -v perl >/dev/null || fail "--live 需要 perl 来探测 pi.lock"
  if ! perl -MFcntl=:flock -e '
      my $file = shift;
      exit 0 unless -e $file;
      open(my $handle, "<", $file) or exit 2;
      exit(flock($handle, LOCK_EX | LOCK_NB) ? 0 : 1);' "$live_base/pi.lock"; then
    holder="$(tr -d '\n' <"$live_base/pi.lock" 2>/dev/null || true)"
    fail "线上有 Pi 任务在用 pi.lock（持有者：${holder:-未知}），本次不启动 Pi：等线上的对话或每日任务结束再试"
  fi
  lock_note="  pi.lock：空闲（线上模式，与线上服务共用这把锁：${live_base}/pi.lock）"
fi

export IA_SERVER_PORT="${IA_SERVER_PORT:-8790}"
export IA_MARKETDATA_ADDR="${IA_MARKETDATA_ADDR:-127.0.0.1:8791}"
export IA_RESEARCH_ADDR="${IA_RESEARCH_ADDR:-127.0.0.1:8792}"
export IA_PORTFOLIO_ADDR="${IA_PORTFOLIO_ADDR:-127.0.0.1:8793}"
export IA_AGENT_ADDR="${IA_AGENT_ADDR:-127.0.0.1:8794}"
export INVESTMENT_ASSISTANT_RUNTIME_BASE="${INVESTMENT_ASSISTANT_RUNTIME_BASE:-$root/.local/pi-smoke/runtime}"
# 默认用一份自己的空配置：使用者配置里的 v3.briefs_dir 会把本次的工作目录和锁放进真实目录
empty_config="$root/.local/pi-smoke/config.json"
export INVESTMENT_ASSISTANT_CONFIG="${INVESTMENT_ASSISTANT_CONFIG:-$empty_config}"
# 只在本机回环上访问，不要页面密码（进程环境里的空值盖过 .env）
export SERVER_PWD="" HERMES_DASHBOARD_PASSWORD="" GIN_MODE=release
gateway="127.0.0.1:${IA_SERVER_PORT}"

if [ -n "$dry" ]; then
  cat <<PLAN
pi-smoke.sh（dry run，什么都没有启动）：
  1. 编译并迁移一次性库，没有运行记录时灌 testdata/mcp/seed.sql
  2. 起 portfolio ${IA_PORTFOLIO_ADDR}、research ${IA_RESEARCH_ADDR}、agent ${IA_AGENT_ADDR}、gateway ${gateway}
  3. 经 gateway 保存运行时 pi 与 IA_SMOKE_PROVIDER / IA_SMOKE_MODEL
  4. 简报：agent brief run --session <库里最近一次运行的交易日>
  5. 对话：经 gateway 新开对话并发一句要查工具的话
  本次模式：${mode}
  Pi 启动器：${INVESTMENT_ASSISTANT_PI_BIN:-~/.local/bin/pi}（仓库根 .env 里的设置也会生效）
  Pi 目录：${INVESTMENT_ASSISTANT_PI_DIR:-~/.pi-ia}
  运行时目录：${INVESTMENT_ASSISTANT_RUNTIME_BASE}
  助手配置：${INVESTMENT_ASSISTANT_CONFIG}
PLAN
  if [ -n "$lock_note" ]; then echo "$lock_note"; fi
  exit 0
fi

provider="${IA_SMOKE_PROVIDER:-}"
model="${IA_SMOKE_MODEL:-}"
[ -n "$provider" ] && [ -n "$model" ] || fail "要指定 IA_SMOKE_PROVIDER 与 IA_SMOKE_MODEL"
[[ "$provider$model" =~ ^[A-Za-z0-9._:/@-]+$ ]] || fail "IA_SMOKE_PROVIDER / IA_SMOKE_MODEL 里有不认识的字符"
command -v psql >/dev/null || fail "需要 psql"

mkdir -p "$INVESTMENT_ASSISTANT_RUNTIME_BASE" "$root/.local/pi-smoke"
if [ "$INVESTMENT_ASSISTANT_CONFIG" = "$empty_config" ]; then echo '{}' >"$empty_config"; fi
go build -o bin/ ./cmd/gateway ./cmd/portfolio ./cmd/research ./cmd/agent ./cmd/ia
./bin/ia migrate
query() { psql "$database" -X -v ON_ERROR_STOP=1 -Atc "$1"; }
if [ "$(query "SELECT count(*) FROM v3_runs")" = 0 ]; then
  psql "$database" -X -q -v ON_ERROR_STOP=1 -f "$root/backend/testdata/mcp/seed.sql" >/dev/null
fi
session="$(query "SELECT max(session) FROM v3_runs WHERE status = 'ok'")"
[ -n "$session" ] || fail "库里没有成功的运行记录"

for addr in "$IA_PORTFOLIO_ADDR" "$IA_RESEARCH_ADDR" "$IA_AGENT_ADDR" "$gateway"; do
  if (exec 3<>"/dev/tcp/${addr%:*}/${addr##*:}") 2>/dev/null; then fail "$addr 已被占用"; fi
done
pids=()
stop_all() {
  trap - INT TERM EXIT
  for pid in ${pids[@]+"${pids[@]}"}; do kill -TERM "$pid" 2>/dev/null || true; done
  wait
}
trap 'stop_all; exit 1' INT TERM
trap stop_all EXIT
for service in portfolio research agent gateway; do
  "./bin/$service" &
  pids+=($!)
done

local_curl() { curl -sS --noproxy '*' "$@"; }
for url in "$IA_PORTFOLIO_ADDR/internal/healthz" "$IA_RESEARCH_ADDR/internal/healthz" "$IA_AGENT_ADDR/internal/healthz" "$gateway/healthz"; do
  up=""
  for _ in $(seq 1 100); do
    if local_curl -f -m 2 -o /dev/null "http://$url" 2>/dev/null; then up=1 && break; fi
    sleep 0.2
  done
  [ -n "$up" ] || fail "$url 没有响应"
done

saved="$(local_curl -m 60 -X PUT -H 'Content-Type: application/json' -w ' %{http_code}' \
  -d "{\"runtime\":\"pi\",\"provider\":\"$provider\",\"model\":\"$model\"}" "http://$gateway/api/settings")"
[[ "$saved" == *" 200" ]] || fail "保存运行时失败：$saved"

failed=0
if [ "$mode" != chat ]; then
  echo "== 简报（交易日 $session）=="
  if result="$(./bin/agent brief run --session "$session")"; then
    echo "简报：待办清单完成。$result"
  else
    echo "简报：未完成或出错。$result"
    failed=1
  fi
fi

if [ "$mode" != brief ]; then
  echo "== 对话 =="
  chat="$(local_curl -m 30 -X POST -H 'Content-Type: application/json' -d '{}' "http://$gateway/api/chats" |
    sed -n 's/.*"chat_id": *"\([0-9a-f-]*\)".*/\1/p')"
  [ -n "$chat" ] || fail "新开对话失败"
  stream="$(local_curl -N -m 900 -X POST -H 'Content-Type: application/json' \
    -d '{"text":"用工具查一下我现在的持仓，然后用两句话说结论。"}' "http://$gateway/api/chats/$chat/messages")"
  echo "$stream"
  tools="$(grep -c '^event: tool_end' <<<"$stream" || true)"
  if grep -q '^event: done' <<<"$stream" && ! grep -q '^event: error' <<<"$stream" && [ "$tools" -gt 0 ]; then
    echo "对话：正常结束，工具调用 $tools 次。"
  else
    echo "对话：不通过（工具调用 $tools 次；要求有 done、没有 error、至少一次工具调用）。"
    failed=1
  fi
fi

echo "== 工具调用记录 =="
query "SELECT mode, tool, coalesce(error, 'ok') FROM v3_tool_calls ORDER BY id DESC LIMIT 20"
if [ "$failed" = 0 ]; then echo "pi-smoke.sh: 通过"; else fail "不通过（见上）"; fi
