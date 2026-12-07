import { cn } from '@/lib/utils'
import { ICONS, type IconName } from './icons'

/** Thin wrapper over lucide-react: two sizes; decorative (aria-hidden) unless `label` is given. */
export function Icon({ name, size = 16, label, className }: { name: IconName; size?: 16 | 20; label?: string; className?: string }) {
  const Glyph = ICONS[name]
  return (
    <Glyph
      size={size}
      className={cn('shrink-0', size === 20 ? 'size-5' : 'size-4', className)}
      aria-hidden={label ? undefined : true}
      aria-label={label}
      role={label ? 'img' : undefined}
    />
  )
}
