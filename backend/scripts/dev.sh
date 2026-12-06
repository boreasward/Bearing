#!/usr/bin/env bash
# 开发用：编译并一次起全部 Go 服务（gateway、marketdata），Ctrl-C 全部停下。任一服务退出时其余一起停。
# 配置同各服务：进程环境与仓库根 .env（见 backend/README.md）。线上仍是 Python 版，本脚本不碰它。
set -euo pipefail
cd "$(dirname "$0")/.."

go build -o bin/ ./cmd/gateway ./cmd/marketdata

pids=()
stop_all() {
  trap - INT TERM EXIT
  for pid in ${pids[@]+"${pids[@]}"}; do kill -TERM "$pid" 2>/dev/null || true; done
  wait
}
trap 'stop_all; exit 0' INT TERM
trap stop_all EXIT

./bin/marketdata &
pids+=($!)
./bin/gateway &
pids+=($!)

while true; do
  for pid in "${pids[@]}"; do
    if ! kill -0 "$pid" 2>/dev/null; then
      echo "dev.sh: 有服务退出了，停掉其余服务" >&2
      exit 1
    fi
  done
  sleep 0.5
done
