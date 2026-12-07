import type { ReactNode } from 'react'

const SIZE = { 1: 'text-xl', 2: 'text-lg', 3: 'text-base' } as const

type Props = { title: string; level?: 1 | 2 | 3; meta?: ReactNode; actions?: ReactNode }

/** Title, one secondary line and one action area on the right (at most one primary button in it). */
export function PageHeader({ title, level = 2, meta, actions }: Props) {
  const Heading = `h${level}` as const
  return (
    <header className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2" data-slot="page-header">
      <div className="grid min-w-0 gap-1">
        <Heading className={`${SIZE[level]} font-serif font-semibold`}>{title}</Heading>
        {meta && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground" data-slot="page-header-meta">
            {meta}
          </div>
        )}
      </div>
      {actions && (
        <div className="flex flex-wrap items-center gap-2" data-slot="page-header-actions">
          {actions}
        </div>
      )}
    </header>
  )
}
