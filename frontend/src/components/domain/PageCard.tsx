import type { ReactNode } from 'react'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'

/** The card of a full view: one kind of data, named by its title. */
export function PageCard({ title, tag, actions, children }: { title: string; tag?: string; actions?: ReactNode; children: ReactNode }) {
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-baseline gap-2">
          {title}
          {tag && <span className="text-xs font-normal text-muted-foreground">{tag}</span>}
        </CardTitle>
        {actions}
      </CardHeader>
      <CardContent className="grid gap-3">{children}</CardContent>
    </Card>
  )
}
