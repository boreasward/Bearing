import type { ReactNode } from 'react'
import { loadErrorText } from '@/api/errors'
import { DataBlock, type BlockState } from './DataBlock'

type Query = { isPending: boolean; isError: boolean; error: unknown; data: unknown; refetch: () => unknown }

type Props = { query: Query; emptyMessage: string; skeleton?: 'row' | 'block' | 'table'; children: ReactNode }

/** A data block fed by a query: loading, the Chinese reason with a retry, or the content. "No run yet" is empty. */
export function QueryBlock({ query, emptyMessage, skeleton, children }: Props) {
  const error = query.isError ? loadErrorText(query.error) : ''
  let state: BlockState = 'ready'
  if (query.isError) state = error === '还没有运行记录' ? 'empty' : 'error'
  else if (query.isPending) state = 'loading'
  else if (query.data === null) state = 'empty'
  return (
    <DataBlock state={state} message={error || emptyMessage} skeleton={skeleton} onRetry={() => void query.refetch()}>
      {children}
    </DataBlock>
  )
}
