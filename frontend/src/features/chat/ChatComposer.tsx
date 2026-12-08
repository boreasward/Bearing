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
export function ChatComposer({ chatId, disabled, loading }: { chatId: string | null; disabled: boolean; loading: boolean }) {
  const [state, store] = useChatTurn()
  const box = useRef<HTMLTextAreaElement>(null)
  const waiting = busy(state)
  // A request for the cursor is for the conversation on screen when it was made. While that one loads it waits; it is
  // dropped when the box cannot be written to, or another conversation is opened first.
  const askedOn = useRef<{ chatId: string | null } | null>(null)
  useEffect(() => {
    if (!state.focusPending) {
      askedOn.current = null
      return
    }
    const same = askedOn.current === null || askedOn.current.chatId === chatId
    if (same && loading) {
      askedOn.current = { chatId }
      return
    }
    if (same && !disabled) box.current?.focus()
    store.focused()
  }, [state.focusPending, disabled, loading, chatId, store])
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
