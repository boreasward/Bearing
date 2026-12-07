// Chat history, read-only: asking, cancelling and starting a chat stay on the old pages until the agent service moves.
import { useChat, useChats } from '@/api/queries'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { fmtBeijing } from '@/lib/format'
import { hrefOf } from '@/lib/router'
import { ChatTurns } from './ChatTurns'

function AllChats() {
  const chats = useChats()
  const rows = chats.data?.chats ?? []
  return (
    <div className="mx-auto grid w-full max-w-[760px] content-start gap-4 p-4">
      <PageHeader level={1} title="对话历史" meta="只读：发消息与新开对话还在旧版页面。" />
      <QueryBlock query={chats} emptyMessage="还没有对话">
        {rows.length === 0 ? (
          <p className="text-sm text-muted-foreground">还没有对话</p>
        ) : (
          <ul className="grid gap-2" aria-label="全部对话">
            {rows.map((chat) => (
              <li key={chat.chat_id} className="flex flex-wrap items-baseline gap-2 text-sm">
                <a className="underline" href={hrefOf({ kind: 'chat', chatId: chat.chat_id })}>
                  {chat.title || '新对话'}
                </a>
                <span className="text-xs text-muted-foreground">{`${chat.model} · ${fmtBeijing(chat.last_message_at)}`}</span>
                {chat.read_only && <span className="text-xs text-muted-foreground">只读</span>}
              </li>
            ))}
          </ul>
        )}
      </QueryBlock>
    </div>
  )
}

function Conversation({ chatId }: { chatId: string }) {
  const chat = useChat(chatId)
  return (
    <div className="mx-auto grid w-full max-w-[760px] content-start gap-[14px] p-4">
      <QueryBlock query={chat} emptyMessage="这段对话还没有消息">
        {chat.data && (
          <>
            {chat.data.chat.read_only && (
              <Alert variant="info">
                <AlertDescription>该对话在切换运行时后变为只读，可看不可写。</AlertDescription>
              </Alert>
            )}
            <ChatTurns chatId={chatId} messages={chat.data.messages} />
          </>
        )}
      </QueryBlock>
    </div>
  )
}

export function ChatPage({ chatId }: { chatId: string | null }) {
  return chatId === null ? <AllChats /> : <Conversation key={chatId} chatId={chatId} />
}
