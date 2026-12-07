import type { RunsData } from '@/api/types'
import { StatusPill } from '@/components/domain/StatusPill'

/** The state of the brief written for one run. */
export function RunStatus({ brief }: { brief: RunsData['runs'][number]['brief'] }) {
  return (
    <span className="flex flex-wrap gap-1">
      <StatusPill domain="daily_run" value={brief?.status ?? 'pending'} />
      {brief?.unfinished && <StatusPill domain="daily_run" value="unfinished" />}
    </span>
  )
}
