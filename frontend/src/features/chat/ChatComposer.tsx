// Where a question is written: context chips, the quick questions, the box, send and cancel.
import { useEffect, useRef, type FormEvent } from 'react'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { ContextChips } from './ContextChips'
import { QuickPrompts } from './QuickPrompts'
import { busy } from './store'
import { useChatTurn } from './useChatTurn'

/** `disabled`: the conversation cannot be written to (still loading, read-only, or not found). */
export function ChatComposer({ chatId, disabled }: { chatId: string | null; disabled: boolean }) {
  const [state, store] = useChatTurn()
  const box = useRef<HTMLTextAreaElement>(null)
  const waiting = busy(state)
  useEffect(() => {
    if (!state.focusPending || disabled) return
    box.current?.focus()
    store.focused()
  }, [state.focusPending, disabled, store])
  const submit = (event: FormEvent) => {
    event.preventDefault()
    void store.send(chatId)
  }
  return (
    <form className="mx-auto grid w-full max-w-[760px] shrink-0 gap-2 bg-card px-4 pt-3 pb-4" onSubmit={submit}>
      <ContextChips chips={state.chips} onRemove={store.removeChip} />
      <QuickPrompts
        disabled={waiting || disabled}
        onSend={(text) => {
          store.setInput(text)
          void store.send(chatId, text)
        }}
      />
      <div className="grid gap-1">
        <Label htmlFor="chat-input">提问</Label>
        <Textarea
          id="chat-input"
          ref={box}
          rows={2}
          value={state.input}
          disabled={disabled}
          placeholder="问点什么…"
          onChange={(event) => store.setInput(event.target.value)}
        />
      </div>
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={waiting || disabled || !state.input.trim()}>
          发送
        </Button>
        {state.activeChatId !== null && (
          <Button type="button" variant="outline" disabled={state.cancelling} onClick={() => void store.cancel()}>
            取消
          </Button>
        )}
      </div>
    </form>
  )
}
