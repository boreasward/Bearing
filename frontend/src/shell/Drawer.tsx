import type { ReactNode } from 'react'
import { PANE_TITLES, useLayout, type DrawerPane } from './layout'

/** The desktop side panel; closed, it stays in the page and is hidden. */
export function Drawer({ drawerPane }: { drawerPane: (pane: DrawerPane) => ReactNode }) {
  const { drawer } = useLayout()
  return (
    <aside data-testid="shell-drawer" aria-label="侧览" hidden={drawer === 'closed'} className="h-full w-[288px] shrink-0 overflow-y-auto border-l bg-background">
      {drawer !== 'closed' && (
        <>
          <h2 className="border-b px-3 py-2 font-serif text-lg font-semibold">{PANE_TITLES[drawer]}</h2>
          <div className="p-3">{drawerPane(drawer)}</div>
        </>
      )}
    </aside>
  )
}
