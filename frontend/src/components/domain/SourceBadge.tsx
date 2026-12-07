import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

/** Where a number came from, and whether it is the backup source (a word as well as a tint). */
export function SourceBadge({ source, fallback = false }: { source: string; fallback?: boolean }) {
  return (
    <Badge data-source={source} data-fallback={fallback ? 'true' : undefined} className={cn('gap-1.5 font-mono', fallback && 'border-warn/40 bg-warn/10')}>
      {source}
      {fallback && <span className="font-sans text-muted-foreground">备源</span>}
    </Badge>
  )
}
