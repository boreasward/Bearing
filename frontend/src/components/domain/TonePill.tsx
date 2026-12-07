import { Badge } from '@/components/ui/badge'
import type { Tone } from '@/lib/status'
import { cn } from '@/lib/utils'
import { PILL } from './tone-style'

/** A pill whose words come from the API: the page keeps no word table of its own, only the tone. */
export function TonePill({ tone, text, title }: { tone: Tone; text: string; title?: string }) {
  return (
    <Badge title={title} data-tone={tone} className={cn('text-foreground', PILL[tone].box)}>
      <span className={cn('size-1.5 shrink-0 rounded-full', PILL[tone].dot)} aria-hidden />
      {text}
    </Badge>
  )
}
