import { Icon } from '@/components/domain/Icon'
import type { IconName } from '@/components/domain/icons'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { PANE_TITLES, useLayout, type DrawerPane } from './layout'

const PANES: { pane: DrawerPane; icon: IconName }[] = [
  { pane: 'dash', icon: 'layout-grid' },
  { pane: 'market', icon: 'trending-up' },
  { pane: 'jobs', icon: 'clock' },
  { pane: 'tools', icon: 'wrench' },
]

type Props = {
  title: string
  session: string | null
  narrow: boolean
  onToggleDrawer: (pane: DrawerPane, trigger: HTMLElement) => void
  onOpenNav: (trigger: HTMLElement) => void
  onOpenSettings: () => void
}

export function TopBar({ title, session, narrow, onToggleDrawer, onOpenNav, onOpenSettings }: Props) {
  const { drawer } = useLayout()
  return (
    <header className="flex flex-wrap items-center justify-between gap-2 border-b bg-background px-3 py-2">
      <div className="flex min-w-0 items-center gap-2">
        {narrow && (
          <Button variant="ghost" size="icon" aria-label="打开左栏" title="打开左栏" onClick={(event) => onOpenNav(event.currentTarget)}>
            <Icon name="menu" />
          </Button>
        )}
        <h1 className="truncate font-serif text-lg font-semibold">{title}</h1>
        <span className="text-xs text-muted-foreground">{session ? `数据截至 ${session}` : '还没有运行记录'}</span>
      </div>
      <div className="flex items-center gap-1" aria-label="侧览面板">
        {PANES.map(({ pane, icon }) => (
          <Button
            key={pane}
            variant="ghost"
            size="icon"
            aria-label={PANE_TITLES[pane]}
            title={PANE_TITLES[pane]}
            aria-pressed={drawer === pane}
            className={cn(drawer === pane && 'bg-muted')}
            onClick={(event) => onToggleDrawer(pane, event.currentTarget)}
          >
            <Icon name={icon} />
          </Button>
        ))}
        <span className="mx-1 h-4 border-l" aria-hidden />
        <Button variant="ghost" size="icon" aria-label="设置" title="设置" onClick={onOpenSettings}>
          <Icon name="settings" />
        </Button>
      </div>
    </header>
  )
}
