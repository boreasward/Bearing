// A page says what it has just written; the conversation on screen shows the line.
import type { ContextChip } from './context'

export const ACTION_EVENT = 'workbench:action'

export function reportAction(text: string): void {
  window.dispatchEvent(new CustomEvent<string>(ACTION_EVENT, { detail: text }))
}

/** 「带进对话」 of a page: the app opens the chat with the subject in front of the next question. */
export const BRING_EVENT = 'workbench:bring'

export function bringToChat(chip: ContextChip): void {
  window.dispatchEvent(new CustomEvent<ContextChip>(BRING_EVENT, { detail: chip }))
}
