// What a tool that writes makes stale. The keys are those of the page writes (INVALIDATES), so that a trade recorded in
// a chat refreshes the same pages as one recorded in a form.
import { INVALIDATES } from '@/api/queries'
import { record, toolError } from '@/lib/data'
import type { WriteStatus } from './CallFrame'

type Keys = readonly (readonly string[])[]

const CONCLUSION: Keys = [...INVALIDATES.planAction, ['signals'], ['briefs']]

export const TOOL_INVALIDATES: Record<string, Keys> = {
  record_trade: INVALIDATES.trade,
  void_record: INVALIDATES.void,
  record_cash_flow: INVALIDATES.cash,
  record_equity: INVALIDATES.reconcile,
  cancel_plan: INVALIDATES.planAction,
  raise_stop: INVALIDATES.planAction,
  confirm_stop_order: INVALIDATES.planAction,
  save_plan: CONCLUSION,
  save_verdict: CONCLUSION,
  save_holding_review: CONCLUSION,
  save_summary: [['briefs'], ['today']],
  watchlist_add: [['watchlist'], ['market'], ['today']],
  watchlist_remove: CONCLUSION,
  ensure_data: [['watchlist'], ['market'], ['today'], ['plans'], ['backtest']],
}

export const isMutatingTool = (tool: string) => Object.hasOwn(TOOL_INVALIDATES, tool)

/** How a call of a writing tool ended; undefined for reading tools and for refusals. */
export function writeStatus(tool: string, data: unknown, error: string | null | undefined): WriteStatus | undefined {
  if (!isMutatingTool(tool) || error || toolError(data)) return undefined
  const result = record(data)
  if (result.write === false) return 'preview'
  return result.replay === true ? 'replayed' : 'written'
}
