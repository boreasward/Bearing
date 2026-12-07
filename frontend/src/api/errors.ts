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
