#!/usr/bin/env bash
# 开发用：编译并一次起全部 Go 服务（gateway、marketdata、research、portfolio），起完经 gateway 自检，
# Ctrl-C 全部停下；任一服务起不来或中途退出时返回非零并停掉其余服务。
# 配置同各服务：进程环境与仓库根 .env（见 backend/README.md）；端口只认进程环境，默认 8790–8793。
# 这些服务会写库，所以只认进程环境里显式给出的本机 55433 一次性库地址（仓库根 .env 里的不算）。
# IA_DEV_DRY_RUN=1：只做地址检查就退出。线上仍是 Python 版，本脚本不碰它。
set -euo pipefail
cd "$(dirname "$0")/.."

export IA_SERVER_PORT="${IA_SERVER_PORT:-8790}"
export IA_MARKETDATA_ADDR="${IA_MARKETDATA_ADDR:-127.0.0.1:8791}"
export IA_RESEARCH_ADDR="${IA_RESEARCH_ADDR:-127.0.0.1:8792}"
export IA_PORTFOLIO_ADDR="${IA_PORTFOLIO_ADDR:-127.0.0.1:8793}"
gateway="127.0.0.1:${IA_SERVER_PORT}"
services=(marketdata portfolio research gateway)

fail() {
  echo "dev.sh: $1" >&2
  exit 1
}

# 地址先查，什么都还没编译、没启动。报错里不带地址，免得把密码打出来。
database="${INVESTMENT_ASSISTANT_DATABASE_URL:-}"
want="postgresql://用户@127.0.0.1:55433/库名"
[ -n "$database" ] || fail "要在进程环境里给开发库地址 INVESTMENT_ASSISTANT_DATABASE_URL（本机 55433 的一次性库，${want}）"
disposable='^postgres(ql)?://([^@/?#,]*@)?(127\.0\.0\.1|localhost|\[::1\]):55433/[A-Za-z0-9_-]+(\?(sslmode|connect_timeout)=[a-z0-9-]+(&(sslmode|connect_timeout)=[a-z0-9-]+)*)?$'
[[ "$database" =~ $disposable ]] || fail "拒绝启动：开发库只能是本机 55433 的一次性库（${want}）"
if [ "${IA_DEV_DRY_RUN:-}" = 1 ]; then exit 0; fi

go build -o bin/ ./cmd/gateway ./cmd/marketdata ./cmd/portfolio ./cmd/research

# 端口先查一遍：别的进程占着时，自检会打到别人身上。
for addr in "$IA_MARKETDATA_ADDR" "$IA_PORTFOLIO_ADDR" "$IA_RESEARCH_ADDR" "$gateway"; do
  if (exec 3<>"/dev/tcp/${addr%:*}/${addr##*:}") 2>/dev/null; then fail "$addr 已被占用"; fi
done

pids=()
stop_all() {
  trap - INT TERM EXIT
  for pid in ${pids[@]+"${pids[@]}"}; do kill -TERM "$pid" 2>/dev/null || true; done
  wait
}
trap 'stop_all; exit 0' INT TERM
trap stop_all EXIT

for service in "${services[@]}"; do
  "./bin/$service" &
  pids+=($!)
done

all_alive() {
  for pid in "${pids[@]}"; do
    kill -0 "$pid" 2>/dev/null || return 1
  done
}

wait_for() {
  for _ in $(seq 1 100); do
    all_alive || fail "有服务没有起来（原因见上面的输出）"
    curl -fsS --noproxy '*' -m 2 -o /dev/null "http://$1" 2>/dev/null && return 0
    sleep 0.2
  done
  fail "$1 没有响应"
}

for addr in "$IA_MARKETDATA_ADDR" "$IA_PORTFOLIO_ADDR" "$IA_RESEARCH_ADDR"; do wait_for "$addr/internal/healthz"; done
wait_for "$gateway/healthz"

# 经 gateway 各取一个已移植的接口与一个转给 Python 的接口。密码经标准输入交给 curl，不出现在进程列表里。
auth=""
password="${SERVER_PWD:-${HERMES_DASHBOARD_PASSWORD:-}}"
if [ -n "$password" ]; then
  credential="${HERMES_DASHBOARD_USER:-jianjustin}:$password"
  credential="${credential//\\/\\\\}"
  auth="user = \"${credential//\"/\\\"}\""
fi

request() {
  local out
  out="$(printf '%s\n' "$auth" | curl -sS --noproxy '*' -m 15 -K - -w '\n%{http_code}' "http://$gateway$1")" || fail "请求失败：$1"
  status="${out##*$'\n'}"
  body="${out%$'\n'*}"
}

# 已移植的接口：200，或空库时的 404 no_run。
for path in /api/account /api/runs; do
  request "$path"
  case "$status" in
    200) ;;
    404) [[ "$body" == *no_run* ]] || fail "$path 返回 404：$body" ;;
    401) echo "dev.sh: gateway 开了鉴权而这里没有密码，跳过 $path 的自检" >&2 ;;
    *) fail "$path 返回 $status：$body" ;;
  esac
done

# 转给 Python 的接口：只要是转过去了就行；Python 没在跑时 gateway 答 502 upstream_unavailable。
request /api/settings
case "$status" in
  502) echo "dev.sh: Python 服务没有运行（${IA_PYTHON_UPSTREAM:-http://127.0.0.1:8787}），未迁移的接口返回 502" >&2 ;;
  404) [[ "$body" != *'"not found"'* ]] || fail "/api/settings 没有转给 Python" ;;
esac

all_alive || fail "有服务没有起来（原因见上面的输出）"
echo "dev.sh: 全部服务已就绪，打开 http://${gateway}（Ctrl-C 停止）"

while all_alive; do sleep 0.5; done
fail "有服务退出了，停掉其余服务"
