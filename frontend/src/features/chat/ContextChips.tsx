// The "[TICKER · 计划 #id]" labels: removable in the composer, plain on a question already asked.
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { chipLabel, type ContextChip } from './context'

export function ContextChips({ chips, onRemove }: { chips: ContextChip[]; onRemove?: (index: number) => void }) {
  if (chips.length === 0) return null
  return (
    <div className="flex flex-wrap gap-1">
      {chips.map((chip, i) =>
        onRemove ? (
          <Button key={i} size="sm" variant="outline" aria-label={`移除 ${chipLabel(chip)}`} onClick={() => onRemove(i)}>
            {chipLabel(chip)} ×
          </Button>
        ) : (
          <Badge key={i}>{chipLabel(chip)}</Badge>
        ),
      )}
    </div>
  )
}
