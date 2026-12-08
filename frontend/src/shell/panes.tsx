// The side panels, by name.
import type { ContextChip } from '@/features/chat/context'
import { DashboardPane } from './DashboardPane'
import { JobsPane } from './JobsPane'
import type { DrawerPane } from './layout'
import { MarketPane } from './MarketPane'
import { ToolsPane } from './ToolsPane'

type PaneProps = { onBring?: (chip: ContextChip) => void }

const PANES: Record<DrawerPane, (props: PaneProps) => React.JSX.Element> = {
  dash: DashboardPane,
  market: MarketPane,
  jobs: JobsPane,
  tools: ToolsPane,
}

/** `onBring`: where 「带进对话」 goes; without it the panels offer none. */
export function drawerPane(pane: DrawerPane, onBring?: (chip: ContextChip) => void) {
  const Pane = PANES[pane]
  return <Pane onBring={onBring} />
}
