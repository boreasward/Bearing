// The two-step write of the page endpoints: ask for the preview (confirmed: false), let the user confirm, send the
// same request with confirmed: true.
import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { post } from './client'
import { writeErrorText } from './errors'
import { invalidateAfter, type WriteKind } from './queries'
import type { WritePreview } from './types'

/** A version 4 UUID. crypto.randomUUID exists only in a secure context; getRandomValues also over plain http. */
function newRequestId(): string {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

type Pending = { path: string; body: Record<string, unknown>; input: string; requestId: string }

/** `onError` is for the writes that have no form to show the reason in. */
export function useTwoStepWrite(kind: WriteKind, onError?: (message: string) => void) {
  const client = useQueryClient()
  const [preview, setPreview] = useState<string | null>(null)
  const [error, setError] = useState('')
  const [phase, setPhase] = useState<'idle' | 'previewing' | 'writing'>('idle')
  const inFlight = useRef(false)
  // Kept until the write succeeds: sending the same input again reuses the request_id, so a write whose answer was
  // lost is not made twice. Changed input is a new request.
  const pending = useRef<Pending | null>(null)

  async function send(next: 'previewing' | 'writing', work: () => Promise<void>): Promise<boolean> {
    if (inFlight.current) return false
    inFlight.current = true
    setPhase(next)
    setError('')
    try {
      await work()
      return true
    } catch (cause) {
      setPreview(null)
      setError(writeErrorText(cause))
      onError?.(writeErrorText(cause))
      return false
    } finally {
      inFlight.current = false
      setPhase('idle')
    }
  }

  /** Step one: confirmed is false (the server requires the key) and it only describes what it would write. */
  const submit = (path: string, body: Record<string, unknown>) =>
    send('previewing', async () => {
      const input = JSON.stringify([path, body])
      const requestId = pending.current?.input === input ? pending.current.requestId : newRequestId()
      pending.current = { path, body, input, requestId }
      const first = await post<WritePreview>(path, { ...body, request_id: requestId, confirmed: false })
      setPreview(first.preview ?? '')
    })

  /** Step two. Resolves true when the write was made. */
  const confirm = () => {
    const request = pending.current
    if (!request) return Promise.resolve(false)
    return send('writing', async () => {
      await post(request.path, { ...request.body, request_id: request.requestId, confirmed: true })
      pending.current = null
      setPreview(null)
      invalidateAfter(client, kind)
    })
  }

  const cancel = () => {
    if (!inFlight.current) setPreview(null)
  }

  return { preview, error, busy: phase !== 'idle', previewing: phase === 'previewing', writing: phase === 'writing', submit, confirm, cancel }
}

export const createChat = () => post<{ chat_id: string }>('/api/chats', {})

/** The answer comes back as a stream of events (see sse.ts); a refusal is JSON with a status. */
export const sendMessage = (chatId: string, text: string, signal: AbortSignal) =>
  fetch(`/api/chats/${encodeURIComponent(chatId)}/messages`, {
    method: 'POST',
    headers: { Accept: 'text/event-stream', 'Content-Type': 'application/json' },
    body: JSON.stringify({ text }),
    signal,
  })

export const cancelTurn = (chatId: string) => post<{ cancelled: boolean }>(`/api/chats/${encodeURIComponent(chatId)}/cancel`, {})
