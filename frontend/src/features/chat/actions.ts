// A page says what it has just written; the conversation on screen shows the line.
export const ACTION_EVENT = 'workbench:action'

export function reportAction(text: string): void {
  window.dispatchEvent(new CustomEvent<string>(ACTION_EVENT, { detail: text }))
}
