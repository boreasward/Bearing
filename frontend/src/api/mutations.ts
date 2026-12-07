// The two-step write of the page endpoints: ask for the preview (confirmed: false), let the user confirm, send the
// same request with confirmed: true.
import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { post } from './client'
import { writeErrorText } from './errors'
import { invalidateAfter, type WriteKind } from './queries'
import type { WritePreview } from './types'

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
      const requestId = pending.current?.input === input ? pending.current.requestId : crypto.randomUUID()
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
