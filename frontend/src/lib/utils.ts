import { clsx, type ClassValue } from 'clsx'
import { extendTailwindMerge } from 'tailwind-merge'

// `text-chat` is a size from app.css; without this tailwind-merge would take it for a colour.
const merge = extendTailwindMerge({ extend: { theme: { text: ['chat'] } } })

/** Join class names; a later utility wins over an earlier one of the same kind. */
export function cn(...inputs: ClassValue[]): string {
  return merge(clsx(inputs))
}
