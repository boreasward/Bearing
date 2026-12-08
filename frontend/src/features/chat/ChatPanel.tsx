// One conversation: what is stored, the turns of this visit, and the composer below.
import { useChat, useChats } from '@/api/queries'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { ChatComposer } from './ChatComposer'
import { ChatEmpty } from './ChatEmpty'
import { ChatTurns, historyItems } from './ChatTurns'
import { busy } from './store'
import { useChatTurn } from './useChatTurn'

const COLUMN = 'mx-auto grid w-full max-w-[760px] content-start gap-[14px] p-4'

export function ChatPanel({ chatId }: { chatId: string | null }) {
  const [state, store] = useChatTurn()
  const chat = useChat(chatId)
  const chats = useChats()
  const conversation = chatId === null ? undefined : state.conversations[chatId]
  const readOnly = chats.data?.chats.find((c) => c.chat_id === chatId)?.read_only ?? chat.data?.chat.read_only ?? false
  const after = conversation?.after ?? null
  const stored = (chat.data?.messages ?? []).filter((message) => after === null || message.seq <= after)
  return (
    <div className="flex h-full w-full flex-col">
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className={COLUMN}>
          {chatId === null ? (
            // no chat to open: the list is still coming, could not be read, or has none
            <QueryBlock query={chats} emptyMessage="还没有对话">
              <ChatEmpty disabled={busy(state)} onNewChat={() => void store.create()} />
            </QueryBlock>
          ) : (
            <QueryBlock query={chat} emptyMessage="这段对话还没有消息">
              <div className="grid gap-[14px]">
                {readOnly && (
                  <Alert variant="info">
                    <AlertDescription>该对话在切换运行时后变为只读，可看不可写。</AlertDescription>
                  </Alert>
                )}
                <ChatTurns key={chatId} chatId={chatId} items={[...historyItems(stored), ...(conversation?.items ?? [])]} />
                {conversation?.feedback.map((line, i) => (
                  <p key={i} role="status" className="text-xs text-muted-foreground">
                    {line}
                  </p>
                ))}
                {conversation?.notice && (
                  <p role="status" className="text-sm">
                    {conversation.notice}
                  </p>
                )}
                {conversation?.error && (
                  <Alert variant="danger">
                    <AlertDescription>{conversation.error}</AlertDescription>
                  </Alert>
                )}
              </div>
            </QueryBlock>
          )}
        </div>
      </div>
      <ChatComposer chatId={chatId} disabled={chatId !== null && (chat.isPending || chat.isError || readOnly)} />
    </div>
  )
}
