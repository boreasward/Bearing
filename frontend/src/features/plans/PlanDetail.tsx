import { planErrorText } from '@/api/errors'
import { usePlan } from '@/api/queries'
import { Skeleton } from '@/components/ui/skeleton'

/** The history of one plan, read when it is first opened. */
export function PlanTimeline({ planId }: { planId: number }) {
  const detail = usePlan(planId)
  if (detail.isError) return <p className="text-xs text-muted-foreground">{planErrorText(detail.error)}</p>
  if (!detail.data) return <Skeleton className="h-4 w-full" />
  return (
    <ul className="grid gap-1 text-xs text-muted-foreground">
      {detail.data.events.map((event, i) => (
        <li key={i}>{`${event.session ?? ''}：${event.reason ?? event.event}`}</li>
      ))}
    </ul>
  )
}
