// The messages of one chat: questions with their context chips, answers with their tool calls.
import { useEffect, useRef, useState } from 'react'
import type { ChatMessage } from '@/api/types'
import { RefLink } from '@/components/domain/RefLink'
import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'
import { chipLabel, parsePrefix } from './context'
import { ToolCall } from './ToolCalls'

export type Message = ChatMessage & { agent_session: string | null }

function Question({ content }: { content: string }) {
  const { chips, rest } = parsePrefix(content)
  return (
    <div className="grid gap-2 justify-self-end rounded-2xl bg-muted p-3 text-[13px] leading-[1.55]">
      {chips.length > 0 && (
        <div className="flex flex-wrap gap-1">
          {chips.map((chip, i) => (
            <Badge key={i}>{chipLabel(chip)}</Badge>
          ))}
        </div>
      )}
      <p className="whitespace-pre-line">{rest}</p>
    </div>
  )
}

function Answer({ chatId, message }: { chatId: string; message: Message }) {
  const refs = (message.tool_refs ?? []).filter((ref) => /^call:\d+$/.test(ref))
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
      {refs.map((ref) => (
        <div key={ref} data-call-ref={ref} className={cn(highlighted === ref && 'rounded-xl ring-2 ring-ring')}>
          <ToolCall chatId={chatId} agentSession={message.agent_session ?? null} reference={ref} />
        </div>
      ))}
      <p className="whitespace-pre-line">
        {message.content.split(/((?:call:\d+|fact:[\w:./-]+))/g).map((part, i) =>
          /^(?:call:\d+|fact:)/.test(part) ? <RefLink key={i} reference={part} onCall={scrollToCall} /> : part,
        )}
      </p>
    </div>
  )
}

export function ChatTurns({ chatId, messages }: { chatId: string; messages: Message[] }) {
  return messages.map((message) =>
    message.role === 'user' ? <Question key={message.seq} content={message.content} /> : <Answer key={message.seq} chatId={chatId} message={message} />,
  )
}
