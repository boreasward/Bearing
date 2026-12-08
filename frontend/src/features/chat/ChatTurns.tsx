// The turns of one conversation: questions with their context chips, answers with their tool calls.
import { memo, useEffect, useRef, useState } from 'react'
import type { ChatMessage } from '@/api/types'
import { RefLink } from '@/components/domain/RefLink'
import { cn } from '@/lib/utils'
import { ContextChips } from './ContextChips'
import { parsePrefix } from './context'
import type { Item, Turn } from './store'
import { ToolCard } from './ToolCard'

export type Message = ChatMessage & { agent_session: string | null }

/** Stored messages as turns: the calls of an answer come above its text, and their tools are read with their results. */
export function historyItems(messages: Message[]): Item[] {
  return messages.map((message) => {
    const key = `stored-${message.seq}`
    if (message.role === 'user') return { key, role: 'user', text: message.content }
    const refs = (message.tool_refs ?? []).filter((ref) => /^call:\d+$/.test(ref))
    const turn: Turn = {
      text: message.content,
      blocks: [
        ...refs.map((ref, i) => ({ kind: 'tool' as const, id: i, tool: '调用结果', ref, state: 'ready' as const })),
        { kind: 'text', text: message.content },
      ],
      finished: 'done',
      agentSession: message.agent_session ?? null,
    }
    return { key, role: 'assistant', history: true, turn }
  })
}

function Question({ text }: { text: string }) {
  const { chips, rest } = parsePrefix(text)
  return (
    <div className="grid gap-2 justify-self-end rounded-2xl bg-muted p-3 text-[13px] leading-[1.55]">
      <ContextChips chips={chips} />
      <p className="whitespace-pre-line">{rest}</p>
    </div>
  )
}

const Answer = memo(function Answer({ chatId, turn, history }: { chatId: string; turn: Turn; history: boolean }) {
  const root = useRef<HTMLDivElement>(null)
  const [highlighted, setHighlighted] = useState<string | null>(null)
  useEffect(() => {
    if (!highlighted) return
    const timer = setTimeout(() => setHighlighted(null), 1500)
    return () => clearTimeout(timer)
  }, [highlighted])
  const scrollToCall = (ref: string) => {
    const card = [...(root.current?.querySelectorAll<HTMLElement>('[data-call-ref]') ?? [])].find((node) => node.dataset.callRef === ref)
    card?.scrollIntoView({ behavior: 'smooth', block: 'center' })
    setHighlighted(ref)
  }
  return (
    <div ref={root} role="article" aria-label="助手回合" className="grid gap-3 text-[13px] leading-[1.55]">
      {turn.finished === 'running' && <span className="text-xs text-muted-foreground">回答中…</span>}
      {turn.blocks.map((block, i) =>
        block.kind === 'tool' ? (
          <div key={i} data-call-ref={block.ref ?? undefined} className={cn(block.ref && highlighted === block.ref && 'rounded-xl ring-2 ring-ring')}>
            <ToolCard chatId={chatId} agentSession={turn.agentSession} block={block} lazy={history} />
          </div>
        ) : (
          <p key={i} className="whitespace-pre-line">
            {block.text.split(/((?:call:\d+|fact:[\w:./-]+))/g).map((part, j) =>
              /^(?:call:\d+|fact:)/.test(part) ? <RefLink key={j} reference={part} onCall={scrollToCall} /> : part,
            )}
          </p>
        ),
      )}
    </div>
  )
})

export function ChatTurns({ chatId, items }: { chatId: string; items: Item[] }) {
  return items.map((item) =>
    item.role === 'user' ? <Question key={item.key} text={item.text} /> : <Answer key={item.key} chatId={chatId} turn={item.turn} history={item.history} />,
  )
}
