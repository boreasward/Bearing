# 切换手册（docs/operations/go-cutover.md）用的函数库：只供手册 source，本仓库没有任何脚本调用它。
#
#   source "$GO/deploy/cutover-lib.sh"
#
# bash 与 zsh 下行为相同（只用两者共有的语法；zsh 里 path、status 是特殊变量，所以不用这两个名字）。
# 每个函数失败时打印一行中文原因并 return 1，不 exit：粘贴进交互终端也不会把终端关掉。
# 约定：AGENTS 是 LaunchAgents 目录（ia_remove / ia_install / ia_reinstall 要用，没设置就拒绝）；
# 域写 gui/<uid>，uid 取 $(id -u)。函数库不做任何写库、推送或 Pi 相关的事。

# ia_fetch URL OUT：输出 HTTP 状态码（连不上为 000），正文写到 OUT。
# 当前 shell 里定义了手册里那个带页面密码的 web 函数就用它，否则直接 curl（不走代理）。
ia_fetch() {
  local url="$1" out="$2" code
  if typeset -f web >/dev/null 2>&1; then
    code="$(web -m 5 -o "$out" -w '%{http_code}' "$url" 2>/dev/null)" || true
  else
    code="$(curl -sS --noproxy '*' -m 5 -o "$out" -w '%{http_code}' "$url" 2>/dev/null)" || true
  fi
  [ -n "$code" ] || code=000
  printf '%s\n' "$code"
}

# ia_wait_ready URL [秒数=30]：每秒一次，状态码 200 即通过；到时仍不是 200 才算失败。
ia_wait_ready() {
  local url="$1" secs="${2:-30}" tmp code="" started="$SECONDS" elapsed
  tmp="$(mktemp)" || { echo "ia_wait_ready：建不了临时文件"; return 1; }
  while :; do
    code="$(ia_fetch "$url" "$tmp")"
    elapsed=$((SECONDS - started))
    if [ "$code" = 200 ]; then
      rm -f "$tmp"
      echo "就绪 $url（$elapsed 秒）"
      return 0
    fi
    [ "$elapsed" -ge "$secs" ] && break
    sleep 1
  done
  rm -f "$tmp"
  echo "$url 在 $secs 秒内没有就绪（最后状态 $code）：做本步回滚"
  return 1
}

# ia_compare PATH PY_BASE GO_BASE：先要求两边都是 200，再比较规范化后的 JSON（去掉 cutoff_at、键排序）。
# 一致返回 0；任一边不是 200、正文不是 JSON、或内容不同都返回 1。IA_VERBOSE=1 时附上 diff。
ia_compare() {
  local route="$1" py="$2" go="$3" dir pc gc
  dir="$(mktemp -d)" || { echo "ia_compare：建不了临时目录"; return 1; }
  pc="$(ia_fetch "$py$route" "$dir/py")"
  gc="$(ia_fetch "$go$route" "$dir/go")"
  if [ "$pc" != 200 ] || [ "$gc" != 200 ]; then
    rm -rf "$dir"
    echo "失败 $route：Python=$pc Go=$gc"
    return 1
  fi
  local filter='walk(if type=="object" then del(.cutoff_at) else . end)'
  if ! jq -S "$filter" "$dir/py" >"$dir/py.norm" 2>/dev/null || ! jq -S "$filter" "$dir/go" >"$dir/go.norm" 2>/dev/null; then
    rm -rf "$dir"
    echo "失败 $route：正文不是合法 JSON"
    return 1
  fi
  if diff -u "$dir/py.norm" "$dir/go.norm" >"$dir/diff"; then
    rm -rf "$dir"
    echo "一致 $route"
    return 0
  fi
  echo "不一致 $route"
  [ "${IA_VERBOSE:-}" = 1 ] && cat "$dir/diff"
  rm -rf "$dir"
  return 1
}

# ia_loaded LABEL：launchctl print 成功即为已加载。
ia_loaded() {
  launchctl print "gui/$(id -u)/$1" >/dev/null 2>&1
}

# ia_wait_gone LABEL [秒数=30]：每秒查一次，直到标签不再加载；超时返回 1。
ia_wait_gone() {
  local label="$1" secs="${2:-30}" i=0
  while ia_loaded "$label"; do
    if [ "$i" -ge "$secs" ]; then
      echo "$label 在 $secs 秒内没有卸载干净"
      return 1
    fi
    sleep 1
    i=$((i + 1))
  done
  return 0
}

# ia_check_loaded LABEL [秒数=30]：直到已加载；标签不以 .daily 结尾（常驻服务）时还要 state = running。
ia_check_loaded() {
  local label="$1" secs="${2:-30}" i=0 out
  while :; do
    out="$(launchctl print "gui/$(id -u)/$label" 2>/dev/null)" && {
      case "$label" in
        *.daily) return 0 ;;
      esac
      case "$out" in
        *"state = running"*) return 0 ;;
      esac
    }
    if [ "$i" -ge "$secs" ]; then
      echo "$label 在 $secs 秒内没有进入已加载且 running 的状态"
      return 1
    fi
    sleep 1
    i=$((i + 1))
  done
}

# ia_remove LABEL...：逐个卸载并删掉 $AGENTS 里的 plist；任何一步失败就停，后面的标签不碰。
ia_remove() {
  local label
  [ -n "${AGENTS:-}" ] || { echo "ia_remove：AGENTS 没有设置"; return 1; }
  for label in "$@"; do
    if ia_loaded "$label"; then
      launchctl bootout "gui/$(id -u)/$label" || { echo "停在 $label：bootout 失败"; return 1; }
      ia_wait_gone "$label" || { echo "停在 $label：等卸载失败"; return 1; }
    fi
    rm -f "$AGENTS/$label.plist" || { echo "停在 $label：删 plist 失败"; return 1; }
  done
}

# ia_install SRC_DIR LABEL...：逐个装载。已加载的只核对；否则复制 plist、bootstrap、核对。失败即停。
ia_install() {
  local src="$1" label
  shift
  [ -n "${AGENTS:-}" ] || { echo "ia_install：AGENTS 没有设置"; return 1; }
  for label in "$@"; do
    if ! ia_loaded "$label"; then
      cp "$src/$label.plist" "$AGENTS/" || { echo "停在 $label：复制 plist 失败"; return 1; }
      launchctl bootstrap "gui/$(id -u)" "$AGENTS/$label.plist" || { echo "停在 $label：bootstrap 失败"; return 1; }
    fi
    ia_check_loaded "$label" || { echo "停在 $label：核对已加载失败"; return 1; }
  done
}

# ia_reinstall SRC_DIR LABEL...：逐个标签先卸后装；第一处失败即返回 1，后面的标签不碰。
ia_reinstall() {
  local src="$1" label
  shift
  [ -n "${AGENTS:-}" ] || { echo "ia_reinstall：AGENTS 没有设置"; return 1; }
  for label in "$@"; do
    ia_remove "$label" && ia_install "$src" "$label" || return 1
  done
}

# ia_check_accepted DIR SHA：DIR 的 HEAD 必须正好是验收的提交，且已跟踪的文件没有未提交的改动，否则返回 1（调用方据此中止、不合并）。
ia_check_accepted() {
  local dir="$1" sha="$2" head want dirty
  head="$(git -C "$dir" rev-parse HEAD 2>/dev/null)" || { echo "读不到 $dir 的 HEAD"; return 1; }
  want="$(git -C "$dir" rev-parse "$sha^{commit}" 2>/dev/null)" || { echo "找不到验收的提交 $sha"; return 1; }
  if [ "$head" != "$want" ]; then
    echo "$dir 的 HEAD 是 $head，验收的提交是 $want：中止，不合并"
    return 1
  fi
  dirty="$(git -C "$dir" status --porcelain --untracked-files=no 2>/dev/null)" || { echo "读不到 $dir 的工作区状态"; return 1; }
  if [ -n "$dirty" ]; then
    echo "$dir 有未提交的改动（构建出的不是验收的提交）：中止，不合并"
    printf '%s\n' "$dirty"
    return 1
  fi
  return 0
}
