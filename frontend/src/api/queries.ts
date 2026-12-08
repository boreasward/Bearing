// One hook per GET endpoint. Data stays until a write invalidates it (INVALIDATES), as the web stores did.
import { keepPreviousData, QueryClient, useQuery } from '@tanstack/react-query'
import { get } from './client'
import type {
  AccountData,
  BacktestHistory,
  BacktestPage,
  BacktestReference,
  Brief,
  BriefListItem,
  CallData,
  ChatMessage,
  ChatRow,
  ChatsData,
  LedgerData,
  MarketData,
  PlanDetail,
  PlansData,
  RetrospectData,
  RunsData,
  Settings,
  SettingsOptions,
  SignalStatsData,
  TodayData,
  WatchDetail,
  WatchlistData,
} from './types'

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity, refetchOnWindowFocus: false, refetchOnReconnect: false } },
  })
}

const read = <T>(path: string) => get<T>(path, { errorDetails: true })

function useGet<T>(key: readonly unknown[], path: string | null, keep = false) {
  return useQuery({
    queryKey: key,
    queryFn: () => read<T>(path!),
    enabled: path !== null,
    placeholderData: keep ? keepPreviousData : undefined,
  })
}

const query = (params: Record<string, string>) => new URLSearchParams(params).toString()

export const useToday = () => useGet<TodayData>(['today'], '/api/today')
export const useMarket = (enabled = true) => useGet<MarketData>(['market'], enabled ? '/api/market' : null)
export const useRuns = () => useGet<RunsData>(['runs'], '/api/runs')
export const useAccount = () => useGet<AccountData>(['account'], '/api/account')
export const useLedger = (limit = 20) => useGet<LedgerData>(['ledger', limit], limit === 20 ? '/api/ledger' : `/api/ledger?limit=${limit}`, true)

export type PlanGroup = 'holdings' | 'pending' | 'ended'
export const usePlans = (group: PlanGroup) => useGet<PlansData>(['plans', 'list', group], `/api/plans?group=${group}`)
export const usePlan = (id: number | null) => useGet<PlanDetail>(['plans', 'detail', id], id === null ? null : `/api/plans/${id}`)

export const useWatchlist = () => useGet<WatchlistData>(['watchlist'], '/api/watchlist')
export const useWatch = (ticker: string | null) =>
  useGet<WatchDetail>(['watchlist', ticker], ticker === null ? null : `/api/watchlist/${encodeURIComponent(ticker.toUpperCase())}`)
export const useSignalStats = () => useGet<SignalStatsData>(['signals', 'stats'], '/api/signals/stats')

/** Asking for more records keeps what is shown; another week does not: its numbers would be read as the new one's. */
export const useRetrospect = (week: string | null, limit: number) =>
  useQuery({
    queryKey: ['retrospect', week, limit],
    queryFn: () => read<RetrospectData>(`/api/retrospect?limit=${limit}${week ? `&week=${week}` : ''}`),
    placeholderData: (previous: RetrospectData | undefined, query) => (query?.queryKey[1] === week ? previous : undefined),
  })

export const useBacktest = () => useGet<BacktestPage>(['backtest'], '/api/backtest')

export type ReferenceTarget = { planId: number } | { ticker: string; kind: string }
export const useBacktestReference = (target: ReferenceTarget | null) =>
  useGet<BacktestReference>(
    ['backtest', 'reference', target],
    target === null
      ? null
      : `/api/backtest/reference?${query('planId' in target ? { plan_id: String(target.planId) } : { ticker: target.ticker, kind: target.kind })}`,
  )
export const useBacktestHistory = (ticker: string | null) =>
  useGet<BacktestHistory>(['backtest', 'history', ticker], ticker === null ? null : `/api/backtest/history?${query({ ticker })}`)

export const useBriefs = () => useGet<{ briefs: BriefListItem[] }>(['briefs'], '/api/briefs?limit=30')
export const useBrief = (session: string | null) =>
  useGet<Brief>(['briefs', session ?? 'latest'], `/api/briefs/${encodeURIComponent(session ?? 'latest')}`)

export const useChats = () => useGet<ChatsData>(['chats'], '/api/chats')
export type ChatDetail = { chat: ChatRow; messages: (ChatMessage & { agent_session: string | null })[] }
export const chatQuery = (id: string) => ({
  queryKey: ['chats', id] as const,
  queryFn: () => read<ChatDetail>(`/api/chats/${encodeURIComponent(id)}`),
})
export const useChat = (id: string | null) => useGet<ChatDetail>(['chats', id], id === null ? null : `/api/chats/${encodeURIComponent(id)}`)

export const toolCallQuery = (id: string, agentSession: string, ref: string) => ({
  queryKey: ['chats', id, 'calls', agentSession, ref] as const,
  queryFn: () => read<CallData>(`/api/chats/${encodeURIComponent(id)}/calls?${query({ agent_session: agentSession, ref })}`),
})
/** The stored result of one tool call; without an agent session there is nothing to ask for. */
export const useToolCall = (id: string, agentSession: string | null, ref: string, enabled = true) =>
  useQuery({ ...toolCallQuery(id, agentSession ?? '', ref), enabled: enabled && agentSession !== null })

export const useSettings = () => useGet<Settings>(['settings'], '/api/settings')
export const useSettingsOptions = () => useGet<SettingsOptions>(['settings', 'options'], '/api/settings/options')

export type WriteKind = 'trade' | 'void' | 'cash' | 'reconcile' | 'planAction' | 'settings'

const LEDGER_CHANGED = [['today'], ['plans'], ['account'], ['ledger'], ['retrospect'], ['watchlist'], ['market']] as const
const CASH_CHANGED = [['account'], ['ledger'], ['today'], ['retrospect']] as const

/** What a successful write makes stale. */
export const INVALIDATES: Record<WriteKind, readonly (readonly string[])[]> = {
  trade: LEDGER_CHANGED,
  void: LEDGER_CHANGED,
  cash: CASH_CHANGED,
  reconcile: CASH_CHANGED,
  planAction: [['plans'], ['today'], ['watchlist'], ['market'], ['retrospect']],
  settings: [['settings'], ['chats']],
}

/** `chatId` is the conversation on screen: new settings make it read-only, so it is read again. */
export function invalidateAfter(client: QueryClient, kind: WriteKind, chatId?: string | null): void {
  for (const queryKey of INVALIDATES[kind]) {
    // the list alone: under ['chats'] there are also the conversations and the results of their calls
    void client.invalidateQueries({ queryKey, exact: queryKey[0] === 'chats' })
  }
  if (kind === 'settings' && chatId) void client.invalidateQueries({ queryKey: ['chats', chatId], exact: true })
}
