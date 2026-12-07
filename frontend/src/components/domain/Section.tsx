import { useId, type ReactNode } from 'react'

const SIZE = { 2: 'text-lg', 3: 'text-base', 4: 'text-sm' } as const

type Props = { title?: string; level?: 2 | 3 | 4; description?: string; actions?: ReactNode; children: ReactNode }

/** A block of a page; with a title it is a region named by its heading. */
export function Section({ title, level = 3, description, actions, children }: Props) {
  const id = useId()
  const Heading = `h${level}` as const
  return (
    <section className="grid gap-3" data-slot="section" aria-labelledby={title ? id : undefined}>
      {(title || actions) && (
        <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-1">
          <div className="grid gap-0.5">
            {title && (
              <Heading id={id} className={`${SIZE[level]} font-serif font-semibold`}>
                {title}
              </Heading>
            )}
            {description && <p className="text-xs text-muted-foreground">{description}</p>}
          </div>
          {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
        </div>
      )}
      {!title && !actions && description && <p className="text-xs text-muted-foreground">{description}</p>}
      {children}
    </section>
  )
}
