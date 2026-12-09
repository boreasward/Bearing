#!/usr/bin/env bash
# 把 deploy/launchd、deploy/systemd 里的 __REPO__、__HOME__ 换成给定路径，写到输出目录（默认仓库的 .local/deploy/）。
# 只生成文件：不安装、不加载。拒绝把结果写进任何 Library/LaunchAgents；放过去是切换时手工做的一步。
set -euo pipefail

fail() {
  echo "render.sh: $1" >&2
  exit 2
}

here="$(cd "$(dirname "$0")" && pwd -P)"
repo="" home="" out="$(dirname "$here")/.local/deploy"
http_proxy="" https_proxy="" no_proxy=""
while [ $# -gt 0 ]; do
  case "$1" in
    --repo | --home | --out | --http-proxy | --https-proxy | --no-proxy)
      [ $# -ge 2 ] && [ -n "$2" ] || fail "$1 缺少取值"
      case "$1" in
        --repo) repo="$2" ;;
        --home) home="$2" ;;
        --out) out="$2" ;;
        --http-proxy) http_proxy="$2" ;;
        --https-proxy) https_proxy="$2" ;;
        --no-proxy) no_proxy="$2" ;;
      esac
      shift 2
      ;;
    *) fail "不认识的参数：$1（用法：render.sh --repo 仓库路径 --home 用户目录 [--out 目录] [--http-proxy 地址] [--https-proxy 地址] [--no-proxy 列表]）" ;;
  esac
done
[ -n "$repo" ] && [ -n "$home" ] || fail "要给出 --repo 和 --home"
case "$repo" in /*) ;; *) fail "--repo 要用绝对路径" ;; esac
case "$home" in /*) ;; *) fail "--home 要用绝对路径" ;; esac
# 代理值要原样写进 plist 与 systemd 单元：含引号、反斜杠、换行的值写不安全，直接拒绝。
for proxy_value in "$http_proxy" "$https_proxy" "$no_proxy"; do
  case "$proxy_value" in
    *\"* | *\\* | *$'\n'* | *$'\r'*) fail "代理值里不能有引号、反斜杠或换行" ;;
  esac
done
case "$out" in /*) ;; *) out="$PWD/$out" ;; esac
case "/$out/" in */../*) fail "--out 里不能有 .." ;; esac

# 输出目录可能还不存在：取最近的已存在祖先解析掉链接，再逐级与各 LaunchAgents 目录比对（同一个 inode，
# 所以大小写不同、经链接指过去都算）。
existing="$out" rest=""
while [ ! -d "$existing" ]; do
  rest="/$(basename "$existing")$rest"
  existing="$(dirname "$existing")"
done
resolved="$(cd "$existing" && pwd -P)"
refused="拒绝写进 Library/LaunchAgents：请先生成到别处，核对后手工安装"
case "$(printf '%s' "$resolved$rest/" | tr '[:upper:]' '[:lower:]')" in
  */library/launchagents/*) fail "$refused" ;;
esac
walk="$resolved"
while :; do
  for agents in "${HOME:-}/Library/LaunchAgents" "$home/Library/LaunchAgents"; do
    if [ -e "$agents" ] && [ "$walk" -ef "$agents" ]; then fail "$refused"; fi
  done
  [ "$walk" = / ] && break
  walk="$(dirname "$walk")"
done

xml() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
replacement() { printf '%s' "$1" | sed -e 's/[\\&|]/\\&/g'; }

# 代理只注入模板里带 __PROXY_ENV__ 标记行的文件（agent：对话里的 Pi 走代理；其余服务与每日任务一律直连，
# 与线上一致）。没给任何代理时标记行直接删掉。
proxy_block() {
  local kind="$1" key value
  for key in HTTP_PROXY HTTPS_PROXY NO_PROXY; do
    case "$key" in
      HTTP_PROXY) value="$http_proxy" ;;
      HTTPS_PROXY) value="$https_proxy" ;;
      NO_PROXY) value="$no_proxy" ;;
    esac
    [ -n "$value" ] || continue
    if [ "$kind" = launchd ]; then
      printf '        <key>%s</key>\n        <string>%s</string>\n' "$key" "$(xml "$value")"
    else
      # systemd 把 % 当说明符：写成 %%
      printf 'Environment="%s=%s"\n' "$key" "$(printf '%s' "$value" | sed -e 's/%/%%/g')"
    fi
  done
}

written=()
for kind in launchd systemd; do
  mkdir -p "$out/$kind"
  for template in "$here/$kind"/*; do
    target="$out/$kind/$(basename "$template")"
    [ ! -L "$target" ] || fail "$target 是链接，不覆盖"
    if [ "$kind" = launchd ]; then
      r="$(replacement "$(xml "$repo")")" h="$(replacement "$(xml "$home")")"
    else
      r="$(replacement "$repo")" h="$(replacement "$home")"
    fi
    sed -e "s|__REPO__|$r|g" -e "s|__HOME__|$h|g" "$template" |
      BLOCK="$(proxy_block "$kind")" awk '
        /__PROXY_ENV__/ { if (ENVIRON["BLOCK"] != "") print ENVIRON["BLOCK"]; next }
        { print }' >"$target"
    written+=("$target")
  done
done
if grep -nE '__[A-Z][A-Z_]*__' "${written[@]}"; then fail "上面的占位符没有替换"; fi
if command -v plutil >/dev/null; then plutil -lint "$out"/launchd/*.plist >/dev/null || fail "plist 检查没有通过"; fi
echo "已生成 ${#written[@]} 个文件到 $out"
