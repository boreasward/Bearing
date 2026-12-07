// The side panels, by name.
import { DashboardPane } from './DashboardPane'
import { JobsPane } from './JobsPane'
import type { DrawerPane } from './layout'
import { MarketPane } from './MarketPane'
import { ToolsPane } from './ToolsPane'

const PANES: Record<DrawerPane, () => React.JSX.Element> = {
  dash: DashboardPane,
  market: MarketPane,
  jobs: JobsPane,
  tools: ToolsPane,
}

export function drawerPane(pane: DrawerPane) {
  const Pane = PANES[pane]
  return <Pane />
}
