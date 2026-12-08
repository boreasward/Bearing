// The chats of the left rail, with the way to start one.
import { Plus } from 'lucide-react'
import type { ChatListItem } from '@/api/types'
import { Button } from '@/components/ui/button'
import { hrefOf } from '@/lib/router'
import { cn } from '@/lib/utils'
import { useLayout } from './layout'

/** 今天 / 本周（周一起）/ 更早 by the Beijing date of the last message. */
function groups(rows: ChatListItem[]) {
  const day = (value: number) => new Date(value + 8 * 60 * 60 * 1000).toISOString().slice(0, 10)
  const today = day(Date.now())
  const weekday = new Date(`${today}T00:00:00Z`).getUTCDay()
  const monday = new Date(Date.parse(`${today}T00:00:00Z`) - ((weekday + 6) % 7) * 86400000).toISOString().slice(0, 10)
  const grouped = ['今天', '本周', '更早'].map((label) => ({ label, rows: [] as ChatListItem[] }))
  for (const chat of [...rows].sort((a, b) => Date.parse(b.last_message_at) - Date.parse(a.last_message_at))) {
    const stamp = Date.parse(chat.last_message_at)
    const date = Number.isFinite(stamp) ? day(stamp) : ''
    grouped[date === today ? 0 : date >= monday && date < today ? 1 : 2].rows.push(chat)
  }
  return grouped.filter((group) => group.rows.length)
}

type Props = { chats: ChatListItem[]; currentChatId: string | null; onNewChat: () => void; onNavigate?: () => void }

export function ChatList({ chats, currentChatId, onNewChat, onNavigate }: Props) {
  const { navCollapsed } = useLayout()
  return (
    <div className={cn('grid gap-2 p-2', navCollapsed && 'justify-items-center')}>
      <Button
        variant="ghost"
        size={navCollapsed ? 'icon' : 'md'}
        className={cn(!navCollapsed && 'justify-start')}
        aria-label="新开对话"
        title="新开对话"
        onClick={() => {
          onNewChat()
          onNavigate?.()
        }}
      >
        <Plus aria-hidden />
        {!navCollapsed && '新开对话'}
      </Button>
      {!navCollapsed && (
        <nav aria-label="对话列表" className="grid gap-3">
          {groups(chats).map((group) => (
            <section key={group.label} aria-label={group.label}>
              <h2 className="px-2 py-1 text-xs text-muted-foreground">{group.label}</h2>
              {group.rows.map((chat) => (
                <a
                  key={chat.chat_id}
                  href={hrefOf({ kind: 'chat', chatId: chat.chat_id })}
                  aria-current={currentChatId === chat.chat_id ? 'page' : undefined}
                  onClick={onNavigate}
                  className={cn('flex items-center gap-1 rounded-md px-2 py-2 text-sm text-foreground hover:bg-muted', currentChatId === chat.chat_id && 'bg-muted')}
                >
                  <span className="min-w-0 flex-1 truncate" title={chat.title || '新对话'}>
                    {chat.title || '新对话'}
                  </span>
                  {chat.read_only && <span className="shrink-0 text-xs text-muted-foreground">只读</span>}
                </a>
              ))}
            </section>
          ))}
          {chats.length === 0 && <p className="px-2 text-xs text-muted-foreground">还没有对话</p>}
        </nav>
      )}
    </div>
  )
}
