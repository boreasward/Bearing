import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

export function Textarea({ className, ...props }: ComponentProps<'textarea'>) {
  return (
    <textarea
      data-slot="textarea"
      className={cn(
        'min-h-16 w-full rounded-xl border border-input bg-card px-3 py-2 text-sm placeholder:text-muted-foreground read-only:bg-muted disabled:opacity-50',
        className,
      )}
      {...props}
    />
  )
}
