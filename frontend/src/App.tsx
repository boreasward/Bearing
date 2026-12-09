import { QueryClientProvider } from '@tanstack/react-query'
import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { HashRouter, Route, Routes, useLocation } from 'react-router'
import { createQueryClient, useChats, useToday } from '@/api/queries'
import { ErrorBoundary } from '@/components/domain/ErrorBoundary'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { AccountPage } from '@/features/account/AccountPage'
import { BacktestPage } from '@/features/backtest/BacktestPage'
import { ACTION_EVENT, BRING_EVENT } from '@/features/chat/actions'
import type { ContextChip } from '@/features/chat/context'
import { ChatPage } from '@/features/chat/ChatPage'
import { ChatStoreProvider, useChatStore } from '@/features/chat/useChatTurn'
import { JobsPage } from '@/features/jobs/JobsPage'
import { MarketPage } from '@/features/market/MarketPage'
import { PlansPage } from '@/features/plans/PlansPage'
import { RetrospectPage } from '@/features/retrospect/RetrospectPage'
import { SettingsSheet } from '@/features/settings/SettingsSheet'
import { TodayPage } from '@/features/today/TodayPage'
import { WatchPage } from '@/features/watch/WatchPage'
import { hrefOf, parseHash, type Route as PageRoute, type ViewName } from '@/lib/router'
import { drawerPane } from '@/shell/panes'
import { Shell } from '@/shell/Shell'

// the gallery is a developer page: it is loaded only when asked for
const UiGallery = lazy(() => import('@/routes/UiGallery').then((m) => ({ default: m.UiGallery })))

const TITLES: Record<ViewName, string> = {
  today: '今日',
  account: '账户',
  market: '行情',
  plans: '计划与持仓',
  watch: '关注',
  retrospect: '复盘',
  backtest: '回测',
  jobs: '定时任务',
}

function View({ route, session }: { route: Extract<PageRoute, { kind: 'view' }>; session: string | null }) {
  switch (route.view) {
    case 'today':
      return <TodayPage session={session} />
    case 'account':
      return <AccountPage />
    case 'market':
      return <MarketPage />
    case 'plans':
      return <PlansPage id={route.id} />
    case 'watch':
      return <WatchPage ticker={route.id} />
    case 'retrospect':
      return <RetrospectPage />
    case 'backtest':
      return <BacktestPage />
    case 'jobs':
      return <JobsPage />
  }
}

function Workbench({ route, session }: { route: Exclude<PageRoute, { kind: 'gallery' }>; session: string | null }) {
  const today = useToday()
  const chats = useChats()
  const [settingsOpen, setSettingsOpen] = useState(false)
  const rows = chats.data?.chats ?? []
  const recent = useRef<string | null>(null)
  const chatId = (route.kind === 'chat' ? route.chatId : recent.current) ?? rows[0]?.chat_id ?? null
  useEffect(() => {
    if (route.kind === 'chat' && chatId) recent.current = chatId
  }, [route.kind, chatId])
  const title = route.kind === 'view' ? TITLES[route.view] : rows.find((row) => row.chat_id === chatId)?.title || '新对话'
  const store = useChatStore()

  const openChat = () => {
    window.location.hash = chatId ? hrefOf({ kind: 'chat', chatId }) : '#'
    store.requestFocus()
  }
  const bring = (chip: ContextChip) => {
    store.addChips([chip])
    openChat()
  }
  const brought = useRef(bring)
  brought.current = bring
  useEffect(() => {
    const onBring = (event: Event) => brought.current((event as CustomEvent<ContextChip>).detail)
    window.addEventListener(BRING_EVENT, onBring)
    return () => window.removeEventListener(BRING_EVENT, onBring)
  }, [])
  useEffect(() => {
    if (!chatId) return
    const onAction = (event: Event) => store.appendFeedback(chatId, (event as CustomEvent<string>).detail)
    window.addEventListener(ACTION_EVENT, onAction)
    return () => window.removeEventListener(ACTION_EVENT, onAction)
  }, [chatId, store])

  return (
    <>
      <Shell
        title={title}
        session={today.data?.session ?? null}
        counts={today.data?.counts ?? null}
        chats={rows}
        currentChatId={chatId}
        route={route}
        onOpenSettings={() => setSettingsOpen(true)}
        onNewChat={() => void store.create()}
        onOpenChat={openChat}
        onBring={bring}
        drawerPane={drawerPane}
      >
        <ErrorBoundary className="p-4" resetKey={route.kind === 'chat' ? `chat ${chatId}` : `${route.view} ${route.id} ${session}`}>
          {route.kind === 'chat' ? <ChatPage chatId={chatId} /> : <View route={route} session={session} />}
        </ErrorBoundary>
      </Shell>
      <SettingsSheet open={settingsOpen} onOpenChange={setSettingsOpen} chatId={chatId} />
    </>
  )
}

/** One catch-all route: the address is read by the same parser as the web pages, so their bookmarks keep working. */
function Page() {
  useLocation() // render again when the address changes
  const hash = window.location.hash.replace(/^#\//, '#')
  const route = parseHash(hash)
  if (route.kind === 'gallery') {
    return (
      <Suspense fallback={null}>
        <UiGallery />
      </Suspense>
    )
  }
  return <Workbench route={route} session={new URLSearchParams(hash.split('?')[1] ?? '').get('session')} />
}

export function App() {
  const [queryClient] = useState(createQueryClient)
  return (
    <QueryClientProvider client={queryClient}>
      <ChatStoreProvider>
        <TooltipProvider>
          <HashRouter>
            <Routes>
              <Route path="*" element={<Page />} />
            </Routes>
          </HashRouter>
          <Toaster />
        </TooltipProvider>
      </ChatStoreProvider>
    </QueryClientProvider>
  )
}
