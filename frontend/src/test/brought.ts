// What the pages have asked to take into the question since the call.
import { BRING_EVENT } from '@/features/chat/actions'
import type { ContextChip } from '@/features/chat/context'

export function listenForBrought(): { chips: ContextChip[]; stop: () => void } {
  const chips: ContextChip[] = []
  const listener = (event: Event) => chips.push((event as CustomEvent<ContextChip>).detail)
  window.addEventListener(BRING_EVENT, listener)
  return { chips, stop: () => window.removeEventListener(BRING_EVENT, listener) }
}
