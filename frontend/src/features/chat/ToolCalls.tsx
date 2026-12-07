// One tool call of an answer: its stored result is read by itself.
import { useChatCall } from '@/api/queries'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { record, toolError } from '@/lib/data'
import { CallShell, type CallMeta, type WriteStatus } from './CallFrame'
import { TOOL_LABELS } from './labels'
import { ResultCard } from './ResultCards'

const MUTATING = new Set([
  'save_plan', 'save_verdict', 'save_holding_review', 'save_summary',
  'record_trade', 'record_cash_flow', 'record_equity',
  'cancel_plan', 'raise_stop', 'confirm_stop_order',
  'void_record', 'watchlist_add', 'watchlist_remove', 'ensure_data',
])

function writeStatus(tool: string, data: unknown, error: string | null): WriteStatus | undefined {
  if (!MUTATING.has(tool) || error || toolError(data)) return undefined
  const result = record(data)
  if (result.write === false) return 'preview'
  return result.replay === true ? 'replayed' : 'written'
}

export function ToolCall({ chatId, agentSession, reference }: { chatId: string; agentSession: string | null; reference: string }) {
  const query = useChatCall(chatId, agentSession, reference)
  const call = query.data
  const available = call ? (call.result_available ?? call.result !== null) : false
  if (call && available && !call.truncated) {
    const data = call.error ? { error: call.error } : call.result
    const session = record(call.result).session
    const meta: CallMeta = {
      tool: call.tool,
      ref: reference,
      session: typeof session === 'string' ? session : null,
      calledAt: call.called_at,
      write: writeStatus(call.tool, data, call.error),
    }
    return <ResultCard data={data} meta={meta} />
  }
  const tool = call?.tool ?? '调用结果'
  const [state, message]: [BlockState, string | undefined] = call
    ? call.truncated && available
      ? ['degraded', '调用结果过大，只保留了截断记录']
      : ['empty', '这次调用早于 v3.2.1，没有保留结果']
    : agentSession === null
      ? ['degraded', '调用已完成，结果不可追溯']
      : query.isError
        ? ['error', '调用结果加载失败，请重试']
        : ['loading', undefined]
  return (
    <CallShell title={TOOL_LABELS[tool] ?? tool} meta={{ tool, ref: reference, session: null, calledAt: call?.called_at ?? null }}>
      <DataBlock state={state} message={message} onRetry={state === 'error' ? () => void query.refetch() : undefined} />
    </CallShell>
  )
}
