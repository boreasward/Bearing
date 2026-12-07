import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

const part = (slot: string, base: string) =>
  function CardPart({ className, ...props }: ComponentProps<'div'>) {
    return <div data-slot={slot} className={cn(base, className)} {...props} />
  }

export const Card = part('card', 'flex flex-col gap-3 overflow-hidden rounded-xl border border-border bg-card py-3 text-card-foreground')
export const CardHeader = part('card-header', 'flex flex-wrap items-start justify-between gap-2 px-4')
export const CardTitle = part('card-title', 'font-serif text-base font-semibold')
export const CardDescription = part('card-description', 'text-xs text-muted-foreground')
export const CardContent = part('card-content', 'px-4')
export const CardFooter = part('card-footer', 'flex items-center gap-2 px-4')
