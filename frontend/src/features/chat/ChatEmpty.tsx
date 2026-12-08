import { Button } from '@/components/ui/button'

export function ChatEmpty({ onNewChat, disabled = false }: { onNewChat: () => void; disabled?: boolean }) {
  return (
    <div className="grid gap-3 py-8">
      <h1 className="font-serif text-xl font-semibold">新开对话</h1>
      <p className="text-sm text-muted-foreground">从市场、持仓或一份计划开始提问。</p>
      <div>
        <Button variant="outline" disabled={disabled} onClick={onNewChat}>
          新开对话
        </Button>
      </div>
    </div>
  )
}
