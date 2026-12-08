// The chat page: the conversation on screen, or the way to start the first one.
import { ChatPanel } from './ChatPanel'

export function ChatPage({ chatId }: { chatId: string | null }) {
  return <ChatPanel chatId={chatId} />
}
