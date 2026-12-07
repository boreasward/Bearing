import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

// Neutral base only: StatusPill supplies the tone classes.
export function Badge({ className, href, ...props }: ComponentProps<'span'> & { href?: string }) {
  const classes = cn(
    'inline-flex h-5 w-fit shrink-0 items-center justify-center gap-1 overflow-hidden rounded-full border border-transparent bg-muted px-2 text-xs font-medium whitespace-nowrap text-foreground [&>svg]:pointer-events-none [&>svg]:size-3',
    className,
  )
  if (href) return <a data-slot="badge" href={href} className={classes} {...(props as ComponentProps<'a'>)} />
  return <span data-slot="badge" className={classes} {...props} />
}
