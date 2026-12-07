import { cva, type VariantProps } from 'class-variance-authority'
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

const alertVariants = cva(
  "relative grid w-full gap-0.5 rounded-md border px-3 py-2 text-left text-sm text-foreground has-[>svg]:grid-cols-[auto_1fr] has-[>svg]:gap-x-2 [&>svg]:row-span-2 [&>svg]:translate-y-0.5 [&>svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        info: 'border-info/40 bg-info/10 [&>svg]:text-info',
        warn: 'border-warn/40 bg-warn/10 [&>svg]:text-warn',
        danger: 'border-destructive/40 bg-destructive/10 [&>svg]:text-destructive',
      },
    },
    defaultVariants: { variant: 'info' },
  },
)

export function Alert({ className, variant, role, ...props }: ComponentProps<'div'> & VariantProps<typeof alertVariants>) {
  const info = (variant ?? 'info') === 'info'
  return <div data-slot="alert" role={role ?? (info ? 'status' : 'alert')} className={cn(alertVariants({ variant }), className)} {...props} />
}

export function AlertTitle({ className, ...props }: ComponentProps<'div'>) {
  return <div data-slot="alert-title" className={cn('font-medium', className)} {...props} />
}

export function AlertDescription({ className, ...props }: ComponentProps<'div'>) {
  return <div data-slot="alert-description" className={cn('text-sm', className)} {...props} />
}
