import { Badge } from '@/components/ui/badge'
import { statusOf, type StatusDomain } from '@/lib/status'
import { cn } from '@/lib/utils'
import { PILL } from './tone-style'

type Props = { domain: StatusDomain; value: string; text?: string; title?: string }

/** The only way to show a status. `text` replaces the label (filled templates); the tone still comes from the table. */
export function StatusPill({ domain, value, text, title }: Props) {
  const info = statusOf(domain, value)
  const look = PILL[info.tone]
  return (
    <Badge
      title={title}
      data-domain={domain}
      data-status={value}
      data-tone={info.tone}
      className={cn('text-foreground', look.box, info.tone === 'running' && 'animate-running')}
    >
      <span className={cn('size-1.5 shrink-0 rounded-full', look.dot)} aria-hidden />
      {text ?? info.label}
    </Badge>
  )
}
