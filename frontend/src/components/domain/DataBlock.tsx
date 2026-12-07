import type { ReactNode } from 'react'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'
import { Icon } from './Icon'
import { StatusPill } from './StatusPill'

export type BlockState = 'loading' | 'empty' | 'not_computed' | 'degraded' | 'error' | 'ready'

type Props = {
  state: BlockState
  /** Why it is empty, what was not computed, which part is incomplete, or the Chinese error reason. */
  message?: string
  skeleton?: 'row' | 'block' | 'table'
  onRetry?: () => void
  retryLabel?: string
  /** Fill the content area and centre the message (not for ready / degraded). */
  page?: boolean
  children?: ReactNode
}

/** The five states of a data block (design-system.md §5) plus `ready`. None is ever blank, a dash or null. */
export function DataBlock({ state, message, skeleton = 'block', onRetry, retryLabel = '重试', page = false, children }: Props) {
  const centered = page && state !== 'ready' && state !== 'degraded'
  return (
    <div className={cn('grid gap-2', centered && 'min-h-[50vh] content-center justify-items-center')} data-slot="data-block" data-state={state}>
      {state === 'loading' && (
        <div className="grid w-full gap-2" role="status" aria-busy="true" aria-label="加载中">
          {skeleton === 'row' && <Skeleton className="h-4 w-full" />}
          {skeleton === 'block' && <Skeleton className="h-24 w-full" />}
          {skeleton === 'table' && (
            <>
              <Skeleton className="h-7 w-full" />
              {Array.from({ length: 5 }, (_, i) => (
                <Skeleton key={i} className="h-5 w-full" />
              ))}
            </>
          )}
        </div>
      )}
      {state === 'empty' && <p className="text-sm text-muted-foreground">{message ?? '暂无数据'}</p>}
      {state === 'not_computed' && (
        <p className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
          {message && <span>{message}</span>}
          <StatusPill domain="block" value="not_computed" />
        </p>
      )}
      {state === 'degraded' && (
        <>
          <Alert variant="warn" className="w-full">
            <Icon name="triangle-alert" />
            <AlertDescription>{message ?? '部分数据不全'}</AlertDescription>
          </Alert>
          {children}
        </>
      )}
      {state === 'error' && (
        <>
          <Alert variant="danger" className="w-full">
            <Icon name="circle-x" />
            <AlertDescription>{message ?? '加载失败'}</AlertDescription>
          </Alert>
          {onRetry && (
            <div>
              <Button size="sm" onClick={() => onRetry()}>
                {retryLabel}
              </Button>
            </div>
          )}
        </>
      )}
      {state === 'ready' && children}
    </div>
  )
}
