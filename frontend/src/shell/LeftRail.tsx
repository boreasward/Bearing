import { Moon, PanelLeft, Sun } from 'lucide-react'
import { useSyncExternalStore } from 'react'
import type { ChatListItem, TodayCounts } from '@/api/types'
import { Button } from '@/components/ui/button'
import type { Route } from '@/lib/router'
import { getTheme, onThemeChange, toggleTheme } from '@/lib/theme'
import { cn } from '@/lib/utils'
import { ChatList } from './ChatList'
import { toggleNav, useLayout } from './layout'
import { QuickEntries } from './QuickEntries'
import { SegmentSwitch } from './SegmentSwitch'

function ThemeSwitch({ collapsed }: { collapsed: boolean }) {
  const dark = useSyncExternalStore(onThemeChange, getTheme) === 'dark'
  const label = dark ? '切换到浅色' : '切换到深色'
  const Glyph = dark ? Sun : Moon
  return (
    <Button
      variant="ghost"
      size={collapsed ? 'icon' : 'md'}
      className={cn(!collapsed && 'justify-start')}
      aria-label={label}
      title={label}
      onClick={toggleTheme}
    >
      <Glyph aria-hidden />
      {!collapsed && label}
    </Button>
  )
}

export type RailProps = {
  counts: TodayCounts | null
  chats: ChatListItem[]
  currentChatId: string | null
  route: Route
  onNewChat: () => void
  onNavigate?: () => void
}

export function LeftRail({ counts, chats, currentChatId, route, onNewChat, onNavigate }: RailProps) {
  const { navCollapsed, navSegment } = useLayout()
  const toggle = navCollapsed ? '展开左栏' : '折叠左栏'
  return (
    <aside aria-label="左栏" className={cn('flex h-full shrink-0 flex-col overflow-y-auto bg-background', navCollapsed ? 'w-[56px]' : 'w-[208px]')}>
      <div className={cn('flex gap-1 border-b p-2', navCollapsed ? 'flex-col items-center' : 'items-center justify-between')}>
        <SegmentSwitch />
        <Button variant="ghost" size="icon" aria-label={toggle} title={toggle} aria-pressed={navCollapsed} onClick={toggleNav}>
          <PanelLeft aria-hidden />
        </Button>
      </div>
      {navSegment === 'quick' ? (
        <QuickEntries counts={counts} route={route} onNavigate={onNavigate} />
      ) : (
        <ChatList chats={chats} currentChatId={currentChatId} onNewChat={onNewChat} onNavigate={onNavigate} />
      )}
      <div className={cn('mt-auto flex flex-col p-2', navCollapsed && 'items-center')}>
        <ThemeSwitch collapsed={navCollapsed} />
      </div>
    </aside>
  )
}
