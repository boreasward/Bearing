// One tool call of an answer in any of its states: running, finished without a ref, interrupted, or with a result.
import { useEffect, useRef, useState } from 'react'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { CallShell } from './CallFrame'
import { TOOL_LABELS } from './labels'
import type { ToolBlock } from './store'
import { ToolCall } from './ToolCalls'

type Props = { chatId: string; agentSession: string | null; block: ToolBlock; lazy?: boolean }

/** `lazy` (the calls of stored history): the result is asked for once the card is in view. */
export function ToolCard({ chatId, agentSession, block, lazy = false }: Props) {
  const root = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(() => !lazy || typeof IntersectionObserver === 'undefined')
  useEffect(() => {
    if (visible || !root.current) return
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        setVisible(true)
        observer.disconnect()
      }
    })
    observer.observe(root.current)
    return () => observer.disconnect()
  }, [visible])

  if (block.state === 'ready' && block.ref) {
    return (
      <div ref={root}>
        <ToolCall chatId={chatId} agentSession={agentSession} reference={block.ref} enabled={visible} />
      </div>
    )
  }
  const title = TOOL_LABELS[block.tool] ?? block.tool
  const [state, message]: [BlockState, string | undefined] =
    block.state === 'calling' ? ['loading', undefined] : block.state === 'untraceable' ? ['degraded', '调用已完成，结果不可追溯'] : ['error', block.error]
  return (
    <CallShell
      title={block.state === 'calling' ? `${title} · 调用中` : title}
      meta={{ tool: block.tool, ref: block.ref ?? '', session: null, calledAt: null }}
    >
      <DataBlock state={state} message={message} />
    </CallShell>
  )
}
