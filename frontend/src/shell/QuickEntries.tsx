import type { TodayCounts } from '@/api/types'
import { Icon } from '@/components/domain/Icon'
import type { IconName } from '@/components/domain/icons'
import { hrefOf, type Route, type ViewName } from '@/lib/router'
import { cn } from '@/lib/utils'
import { useLayout } from './layout'

const ENTRIES: { view: ViewName; label: string; icon: IconName }[] = [
  { view: 'today', label: '今日', icon: 'calendar-days' },
  { view: 'account', label: '账户', icon: 'wallet' },
  { view: 'market', label: '行情', icon: 'trending-up' },
  { view: 'plans', label: '计划与持仓', icon: 'list' },
  { view: 'watch', label: '关注', icon: 'eye' },
  { view: 'retrospect', label: '复盘', icon: 'history' },
  { view: 'backtest', label: '回测', icon: 'activity' },
  { view: 'jobs', label: '定时任务', icon: 'clock' },
]

function countOf(view: ViewName, counts: TodayCounts | null): number | null {
  if (!counts) return null
  if (view === 'today') return counts.actions
  if (view === 'plans') return counts.holdings + counts.pending
  if (view === 'watch') return counts.signals
  return null
}

export function QuickEntries({ counts, route, onNavigate }: { counts: TodayCounts | null; route: Route; onNavigate?: () => void }) {
  const { navCollapsed } = useLayout()
  return (
    <nav aria-label="快捷入口" className="grid gap-1 p-2">
      {ENTRIES.map((entry) => {
        const current = route.kind === 'view' && route.view === entry.view
        const badge = countOf(entry.view, counts)
        return (
          <a
            key={entry.view}
            href={hrefOf({ kind: 'view', view: entry.view, id: null })}
            aria-label={entry.label}
            title={navCollapsed ? entry.label : undefined}
            aria-current={current ? 'page' : undefined}
            onClick={onNavigate}
            className={cn(
              'relative flex min-h-8 items-center gap-2 rounded-md px-2 text-sm text-foreground hover:bg-muted',
              current && 'bg-muted font-semibold',
              navCollapsed && 'justify-center',
            )}
          >
            <Icon name={entry.icon} />
            {!navCollapsed && <span>{entry.label}</span>}
            {badge !== null && (
              <span
                aria-label={`${entry.label} ${badge} 项`}
                className={navCollapsed ? 'absolute top-1 right-1 size-1 rounded-full bg-primary' : 'ml-auto text-xs text-muted-foreground tabular-nums'}
              >
                {navCollapsed ? null : badge}
              </span>
            )}
          </a>
        )
      })}
    </nav>
  )
}
