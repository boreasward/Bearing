import { cn } from '@/lib/utils'

export type TabNavItem = { href: string; label: string; current: boolean; badge?: string | number; badgeLabel?: string }

/** Route-level tabs are navigation: links with aria-current, not a tablist. */
export function TabNav({ label, items }: { label: string; items: TabNavItem[] }) {
  return (
    <nav aria-label={label} className="flex gap-1 overflow-x-auto border-b border-border">
      {items.map((item) => (
        <a
          key={item.href}
          href={item.href}
          aria-current={item.current ? 'page' : undefined}
          className={cn(
            '-mb-px inline-flex h-8 shrink-0 items-center gap-1.5 border-b-2 px-3 text-sm font-medium transition-colors',
            item.current ? 'border-primary text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
          )}
        >
          {item.label}
          {item.badge !== undefined && (
            <span aria-label={item.badgeLabel} title={item.badgeLabel} className="rounded-full bg-muted px-1.5 text-xs leading-5 text-foreground">
              {item.badge}
            </span>
          )}
        </a>
      ))}
    </nav>
  )
}
