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
while [ $# -gt 0 ]; do
  case "$1" in
    --repo | --home | --out)
      [ $# -ge 2 ] && [ -n "$2" ] || fail "$1 缺少取值"
      case "$1" in
        --repo) repo="$2" ;;
        --home) home="$2" ;;
        --out) out="$2" ;;
      esac
      shift 2
      ;;
    *) fail "不认识的参数：$1（用法：render.sh --repo 仓库路径 --home 用户目录 [--out 目录]）" ;;
  esac
done
[ -n "$repo" ] && [ -n "$home" ] || fail "要给出 --repo 和 --home"
case "$repo" in /*) ;; *) fail "--repo 要用绝对路径" ;; esac
case "$home" in /*) ;; *) fail "--home 要用绝对路径" ;; esac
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
    sed -e "s|__REPO__|$r|g" -e "s|__HOME__|$h|g" "$template" >"$target"
    written+=("$target")
  done
done
if grep -nE '__[A-Z][A-Z_]*__' "${written[@]}"; then fail "上面的占位符没有替换"; fi
if command -v plutil >/dev/null; then plutil -lint "$out"/launchd/*.plist >/dev/null || fail "plist 检查没有通过"; fi
echo "已生成 ${#written[@]} 个文件到 $out"
