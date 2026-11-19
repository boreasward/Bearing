<script lang="ts">
  import { Badge } from '$lib/ui/badge/index'
  import { cn } from '$lib/utils.js'
  import { statusOf, type StatusDomain } from './status'
  import { PILL } from './tone-style'

  // The only way to show a status. Colour carries the tone, the label is always text. `text` replaces the label
  // (for templates with placeholders, e.g. EXECUTION_TEXT.adopted once filled in); the tone still comes from the table.
  let { domain, value, text, title }: { domain: StatusDomain; value: string; text?: string; title?: string } = $props()

  const info = $derived(statusOf(domain, value))
  const look = $derived(PILL[info.tone])
</script>

<Badge
  {title}
  data-domain={domain}
  data-status={value}
  data-tone={info.tone}
  class={cn('text-foreground', look.box, info.tone === 'running' && 'animate-running')}
>
  <span class={cn('size-1.5 shrink-0 rounded-full', look.dot)} aria-hidden="true"></span>
  {text ?? info.label}
</Badge>
