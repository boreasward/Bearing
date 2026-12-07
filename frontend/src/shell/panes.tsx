// The side panels. Their content has not moved yet: each one points at the full view that has.
import type { DrawerPane } from './layout'

const VIEWS: Record<DrawerPane, { href: string; label: string } | null> = {
  dash: { href: '#today', label: '打开今日' },
  market: { href: '#market', label: '打开行情' },
  jobs: { href: '#jobs', label: '打开定时任务' },
  tools: null,
}

export function drawerPane(pane: DrawerPane) {
  const view = VIEWS[pane]
  return (
    <div className="grid gap-2 text-sm">
      <p className="text-muted-foreground">这个侧览还没有搬到新版。</p>
      {view && (
        <a href={view.href} className="text-primary underline underline-offset-4">
          {view.label}
        </a>
      )}
    </div>
  )
}
