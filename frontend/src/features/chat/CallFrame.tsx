// The frame around one tool result: title, how it was written, where it came from, and its error or empty state.
import type { ReactNode } from 'react'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { record, toolError } from '@/lib/data'
import { fmtBeijing } from '@/lib/format'
import type { ContextChip } from './context'
import { useBring } from './useChatTurn'

export type WriteStatus = 'written' | 'preview' | 'replayed'
export type CallMeta = { tool: string; ref: string; session: string | null; calledAt: string | null; write?: WriteStatus }

export const sourceLine = (meta: CallMeta) =>
  meta.ref
    ? `${meta.tool} · ${meta.ref} · ${meta.session ?? (meta.calledAt ? fmtBeijing(meta.calledAt) : '时点未记录')}`
    : meta.tool // a call still running, or one that left no ref

type ShellProps = { title: string; meta: CallMeta; badges?: ReactNode; calcVersion?: string | null; action?: ReactNode; children: ReactNode }

export function CallShell({ title, meta, badges, calcVersion, action, children }: ShellProps) {
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <div className="grid gap-0.5">
          <CardTitle className="flex flex-wrap items-center gap-2">
            {title}
            {badges}
          </CardTitle>
          <CardDescription className="font-mono text-xs">{`${sourceLine(meta)}${calcVersion ? ` · ${calcVersion}` : ''}`}</CardDescription>
        </div>
        {action}
      </CardHeader>
      <CardContent className="grid gap-3">{children}</CardContent>
    </Card>
  )
}

/** `subject` is what 就这个继续问 brings along; without one, the ticker the result names. */
type FrameProps = Omit<ShellProps, 'action'> & { data: unknown; emptyMessage?: string; subject?: ContextChip | null }

export function CallFrame({ title, data, meta, badges, calcVersion, emptyMessage = '这次查询没有返回记录', subject, children }: FrameProps) {
  const bring = useBring()
  const ticker = record(data).ticker
  const chip = subject ?? (typeof ticker === 'string' ? { ticker, id: null } : null)
  const error = toolError(data)
  const preview = record(data).write === false
  const empty = data === null || data === undefined || (Array.isArray(data) && data.length === 0)
  const write: WriteStatus | undefined = preview ? 'preview' : meta.write
  const state: BlockState = error ? 'error' : empty ? 'empty' : 'ready'
  return (
    <CallShell
      title={title}
      meta={meta}
      calcVersion={calcVersion}
      action={
        chip && !error && !preview ? (
          <Button size="sm" variant="ghost" onClick={() => bring(chip)}>
            就这个继续问
          </Button>
        ) : null
      }
      badges={
        <>
          {!error && write && <StatusPill domain="write" value={write} />}
          {!error && !preview && badges}
        </>
      }
    >
      <DataBlock state={state} message={error ?? emptyMessage}>
        {preview ? <p className="text-sm">{String(record(data).preview ?? '请确认后写入')}</p> : children}
      </DataBlock>
    </CallShell>
  )
}
