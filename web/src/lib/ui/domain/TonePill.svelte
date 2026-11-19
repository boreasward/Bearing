<script lang="ts">
  import { Badge } from '$lib/ui/badge/index'
  import { cn } from '$lib/utils.js'
  import type { Tone } from './status'
  import { PILL } from './tone-style'

  // A pill whose words come from the API (`trend_text`, signal `text`, `outcome_text`): the page keeps no word
  // table of its own, only the tone. For vocabularies the page owns, use StatusPill.
  let { tone, text, title }: { tone: Tone; text: string; title?: string } = $props()
  const look = $derived(PILL[tone])
</script>

<Badge {title} data-tone={tone} class={cn('text-foreground', look.box)}>
  <span class={cn('size-1.5 shrink-0 rounded-full', look.dot)} aria-hidden="true"></span>
  {text}
</Badge>
