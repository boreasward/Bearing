// The two readings of the error envelope {"error": code, "detail"?: text} the web pages use.

/** For writes: show the Chinese part of "code: 说明", otherwise the message as it is. */
export function errorText(error: unknown): string {
  const message = error instanceof Error ? error.message : String(error)
  const match = message.match(/^[a-z_]+: (.+)$/s)
  return match ? match[1] : message
}

/** For reads: a Chinese reason, never a bare code or a stack. */
export function loadErrorText(cause: unknown): string {
  const message = cause instanceof Error ? cause.message : String(cause)
  const chinese = message.match(/^[a-z_]+:\s*(.*[㐀-鿿].*)$/s)
  if (chinese) return chinese[1]
  if (message === 'no_brief') return '今天还没有简报'
  if (message === 'no_run') return '还没有运行记录'
  if (message === 'no_chat') return '找不到这段对话'
  if (message === 'unknown_call') return '找不到这次调用记录'
  if (message === 'unknown_ticker') return '这只股票不在关注名单，也没有持仓'
  if (message === 'HTTP 401') return '请先登录后重试'
  if (cause instanceof TypeError) return '网络连接失败，请稍后重试'
  return '服务暂时不可用，请稍后重试'
}

/** For the reading of one plan: a plan that does not exist is said in Chinese, other answers are shown as they are. */
export function planErrorText(cause: unknown): string {
  const text = errorText(cause)
  return text === 'unknown_plan' ? WRITE_CODES.unknown_plan : text
}

const WRITE_CODES: Record<string, string> = {
  unknown_plan: '找不到这份计划',
  unknown_target: '找不到这条记录',
  unknown_ticker: '这只股票不在关注名单，也没有持仓',
  no_run: '还没有运行记录',
  invalid_ticker: '股票代码不合法，请填美股代码',
  not_open: '这份计划不在持仓中，请刷新页面后再试',
  not_pending: '这份计划已经不是待入场状态，请刷新页面后再试',
  no_bars: '这只股票还没有日线数据',
  upstream_unavailable: '服务暂时不可用，请稍后重试',
}

/** For a failed write: the reason in Chinese, including when nothing was reached. */
export function writeErrorText(cause: unknown): string {
  if (cause instanceof TypeError) return '网络连接失败，请稍后重试'
  if (cause instanceof SyntaxError) return '服务暂时不可用，请稍后重试' // the answer was not JSON
  const text = errorText(cause)
  return WRITE_CODES[text] ?? text
}
