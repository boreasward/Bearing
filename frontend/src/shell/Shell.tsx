// The three-column workbench: left rail, main area, side panel. Below 1024px the rail and the panel are sheets.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'
import type { ContextChip } from '@/features/chat/context'
import { useMedia } from '@/lib/media'
import { Drawer } from './Drawer'
import { closeDrawer, PANE_TITLES, toggleDrawer, useLayout, type DrawerPane } from './layout'
import { LeftRail, type RailProps } from './LeftRail'
import { TopBar } from './TopBar'

export type ShellProps = Omit<RailProps, 'onNavigate'> & {
  title: string
  session: string | null
  onOpenSettings: () => void
  /** Cmd/Ctrl+K: go to the chat and write. */
  onOpenChat: () => void
  /** 「带进对话」 of the side panels. */
  onBring: (chip: ContextChip) => void
  drawerPane: (pane: DrawerPane, onBring: (chip: ContextChip) => void) => ReactNode
  children: ReactNode
}

export function Shell({ title, session, onOpenSettings, onOpenChat, onBring, drawerPane, children, ...rail }: ShellProps) {
  const narrow = useMedia('(max-width: 1023px)')
  const { drawer } = useLayout()
  const [navOpen, setNavOpen] = useState(false)
  const trigger = useRef<HTMLElement | null>(null)

  // one sheet at a time: a panel opened by anything closes the navigation
  useEffect(() => {
    if (drawer !== 'closed' || !narrow) setNavOpen(false)
  }, [drawer, narrow])

  const openNav = (from: HTMLElement) => {
    trigger.current = from
    closeDrawer()
    setNavOpen(true)
  }
  const openPane = (pane: DrawerPane, from: HTMLElement) => {
    trigger.current = from
    setNavOpen(false)
    toggleDrawer(pane)
  }
  const close = () => {
    setNavOpen(false)
    closeDrawer()
  }

  // On the way to the chat the sheets close and keep their hands off the focus: it belongs to the question box.
  const toChat = (go: () => void) => {
    trigger.current = null
    setNavOpen(false)
    if (narrow) closeDrawer()
    go()
  }
  const bring = (chip: ContextChip) => toChat(() => onBring(chip))
  const shortcut = useRef(() => {})
  shortcut.current = () => toChat(onOpenChat)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== 'k') return
      event.preventDefault()
      shortcut.current()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  // the content of the sheet while it is closing
  const lastPane = useRef<DrawerPane>('dash')
  if (drawer !== 'closed') lastPane.current = drawer
  const sheetPane = drawer === 'closed' ? lastPane.current : drawer

  return (
    <div className="flex h-dvh min-h-0 w-full overflow-hidden bg-background text-foreground">
      {!narrow && (
        <div data-testid="shell-rail" className="shrink-0 border-r">
          <LeftRail {...rail} />
        </div>
      )}
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar title={title} session={session} narrow={narrow} onToggleDrawer={openPane} onOpenNav={openNav} onOpenSettings={onOpenSettings} />
        <div className="flex min-h-0 flex-1">
          <main data-testid="shell-main" className="min-w-0 flex-1 overflow-y-auto bg-card">
            {children}
          </main>
          {!narrow && <Drawer drawerPane={(pane) => drawerPane(pane, bring)} />}
        </div>
      </div>
      {narrow && (
        <Sheet open={navOpen || drawer !== 'closed'} onOpenChange={(open) => !open && close()}>
          <SheetContent
            side={navOpen ? 'left' : 'right'}
            className="gap-0 p-0"
            aria-describedby={undefined}
            onCloseAutoFocus={(event) => {
              event.preventDefault()
              trigger.current?.focus()
            }}
          >
            {navOpen ? (
              <>
                <SheetTitle className="sr-only">导航</SheetTitle>
                <LeftRail {...rail} onNavigate={() => setNavOpen(false)} />
              </>
            ) : (
              <>
                <SheetTitle className="border-b px-3 py-2 font-serif font-semibold">{PANE_TITLES[sheetPane]}侧览</SheetTitle>
                <div className="p-3">{drawerPane(sheetPane, bring)}</div>
              </>
            )}
          </SheetContent>
        </Sheet>
      )}
    </div>
  )
}
