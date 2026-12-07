import { ChevronRight } from 'lucide-react'
import { Fragment, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { NARROW_QUERY, useMedia } from '@/lib/media'
import { cn } from '@/lib/utils'

export type Column<T> = {
  key: string
  header: string
  /** `num` is right-aligned with tabular numerals. */
  align?: 'left' | 'num' | 'center'
  /** Tooltip on the header. */
  title?: string
  /** Custom cell; without it the value is shown as text. */
  cell?: (row: T) => ReactNode
  /** Plain-text accessor; defaults to `row[key]`. */
  value?: (row: T) => string | number | null | undefined
  /** Field name in card mode; defaults to `header`. */
  cardLabel?: string
  hideInCards?: boolean
}

export type RowGroup<T> = {
  key: string
  label: string
  rows: T[]
  /** Greyed-out group (ended, voided rows). */
  muted?: boolean
  collapsible?: boolean
  /** Initial state of a collapsible group; the user's clicks take over afterwards. */
  open?: boolean
  onToggle?: (open: boolean) => void
}

export type HeaderGroup = { label: string; span: number }

type Key = string | number

type Props<T> = {
  columns: Column<T>[]
  rows?: T[]
  groups?: RowGroup<T>[]
  rowKey: (row: T) => Key
  caption?: string
  /** Accessible name of the table (and of the card list) without a visible caption. */
  ariaLabel?: string
  expandLabel?: (row: T, open: boolean) => string
  headerGroups?: HeaderGroup[]
  expandable?: (row: T) => ReactNode
  /** Controlled set of expanded row keys; without it the table keeps its own. */
  expanded?: ReadonlySet<Key>
  onExpandedChange?: (expanded: Set<Key>) => void
  muted?: (row: T) => boolean
  cards?: 'never' | 'narrow'
  pageSize?: number
  sticky?: boolean
}

type Block<T> = { key: string; label?: string; rows: T[]; muted: boolean; group?: RowGroup<T> }

// A long status label wraps inside a card instead of pushing it past a 375px screen.
const WRAPPING_BADGES =
  '[&_[data-slot=badge]]:h-auto [&_[data-slot=badge]]:min-h-5 [&_[data-slot=badge]]:max-w-full [&_[data-slot=badge]]:justify-start [&_[data-slot=badge]]:rounded-[10px] [&_[data-slot=badge]]:py-0.5 [&_[data-slot=badge]]:whitespace-normal'

const alignClass = <T,>(c: Column<T>) => (c.align === 'num' ? 'text-right tabular-nums' : c.align === 'center' ? 'text-center' : 'text-left')

function content<T>(column: Column<T>, row: T): ReactNode {
  if (column.cell) return column.cell(row)
  const value = column.value ? column.value(row) : (row as Record<string, unknown>)[column.key]
  return value === null || value === undefined ? '' : String(value)
}

/** The tables of the pages: groups, row expansion, paging, muted rows and a card form on narrow screens. */
export function DataTable<T>({
  columns,
  rows = [],
  groups,
  rowKey,
  caption,
  ariaLabel,
  expandLabel,
  headerGroups,
  expandable,
  expanded: controlled,
  onExpandedChange,
  muted,
  cards = 'never',
  pageSize = 50,
  sticky = true,
}: Props<T>) {
  const uid = useId()
  const narrow = useMedia(NARROW_QUERY)
  const [own, setOwn] = useState<Set<Key>>(() => new Set())
  const expanded = controlled ?? own
  const [groupOpen, setGroupOpen] = useState<Record<string, boolean>>({})

  // Paging: `pageSize` rows across the open groups; other rows in the data start again at the first page.
  const blocks: Block<T>[] = groups
    ? groups.map((g) => ({ key: g.key, label: g.label, rows: g.rows, muted: Boolean(g.muted), group: g }))
    : [{ key: '', rows, muted: false }]
  const signature = blocks.map((b) => `${b.key}:${b.rows.map(rowKey).join(',')}`).join('|')
  const [paging, setPaging] = useState({ signature, extra: 0 })
  if (paging.signature !== signature) setPaging({ signature, extra: 0 })
  const limit = pageSize === 0 ? Infinity : pageSize + (paging.signature === signature ? paging.extra : 0)

  // Sticky headers only stick to the page when the container does not scroll, so at >= 1024px the container stays
  // overflow-visible while the table fits and scrolls on its own once it is wider than its room (design-system §6.3).
  const tableRef = useRef<HTMLDivElement>(null)
  const [fits, setFits] = useState(false)
  useEffect(() => {
    const table = tableRef.current?.querySelector('table')
    const box = table?.parentElement
    if (!sticky || !table || !box || typeof ResizeObserver === 'undefined') return
    const measure = () => {
      box.style.overflowX = 'auto'
      setFits(table.offsetWidth <= box.clientWidth)
      box.style.overflowX = ''
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(table)
    window.addEventListener('resize', measure)
    return () => {
      observer.disconnect()
      window.removeEventListener('resize', measure)
    }
  }, [sticky, narrow, cards])

  const isOpen = (b: Block<T>) => !b.group?.collapsible || (groupOpen[b.key] ?? b.group.open ?? true)
  const toggleGroup = (b: Block<T>) => {
    const next = !isOpen(b)
    setGroupOpen((current) => ({ ...current, [b.key]: next }))
    b.group?.onToggle?.(next)
  }

  let left = limit
  let hidden = 0
  const view = blocks
    .map((block) => {
      const open = isOpen(block)
      const shown = block.rows.slice(0, open ? Math.max(0, Math.min(left, block.rows.length)) : 0)
      left -= shown.length
      if (open) hidden += block.rows.length - shown.length
      return { block, open, shown }
    })
    // a group wholly beyond the page limit gets no header yet; collapsed and empty groups keep theirs
    .filter((x) => !(x.open && x.shown.length === 0 && x.block.rows.length > 0))

  const toggleRow = (row: T) => {
    const next = new Set(expanded)
    const key = rowKey(row)
    if (!next.delete(key)) next.add(key)
    setOwn(next)
    onExpandedChange?.(next)
  }
  const detailId = (row: T) => `${uid}-detail-${String(rowKey(row))}`
  const isMuted = (row: T, block: Block<T>) => block.muted || (muted?.(row) ?? false)
  const columnCount = columns.length + (expandable ? 1 : 0)

  const expandButton = (row: T, extra?: string) => {
    const open = expanded.has(rowKey(row))
    return (
      <Button
        variant="ghost"
        size="icon"
        className={cn('size-6', extra)}
        aria-label={expandLabel ? expandLabel(row, open) : '展开详情'}
        aria-expanded={open}
        aria-controls={detailId(row)}
        onClick={() => toggleRow(row)}
      >
        <ChevronRight className={open ? 'rotate-90' : undefined} aria-hidden />
      </Button>
    )
  }

  const groupLabel = (block: Block<T>, open: boolean) =>
    block.group?.collapsible ? (
      <Button variant="ghost" size="sm" className="h-auto px-1 text-xs" aria-expanded={open} onClick={() => toggleGroup(block)}>
        <ChevronRight className={cn('size-3.5', open && 'rotate-90')} aria-hidden />
        {`${block.label}（${block.rows.length}）`}
      </Button>
    ) : (
      <span className="text-xs font-medium">{`${block.label}（${block.rows.length}）`}</span>
    )

  const more = hidden > 0 && (
    <div className="pt-2">
      <Button size="sm" onClick={() => setPaging((current) => ({ signature, extra: current.extra + pageSize }))}>
        显示更多（还有 {hidden} 行）
      </Button>
    </div>
  )

  if (cards === 'narrow' && narrow) {
    return (
      <>
        <div className="grid gap-3">
          {caption && <p className="text-xs text-muted-foreground">{caption}</p>}
          {view.map(({ block, open, shown }) => (
            <div key={block.key} className="grid gap-2">
              {block.label !== undefined && <div className={cn(block.muted && 'text-muted-foreground')}>{groupLabel(block, open)}</div>}
              {open && (
                <ul role="list" aria-label={block.label ?? ariaLabel} className="grid gap-2">
                  {shown.map((row) => (
                    <li
                      key={rowKey(row)}
                      className={cn('rounded-md border border-border bg-card p-3 text-sm shadow-1', WRAPPING_BADGES, isMuted(row, block) && 'text-muted-foreground')}
                      data-muted={isMuted(row, block) ? 'true' : undefined}
                    >
                      <dl className="grid grid-cols-[auto_1fr] items-baseline gap-x-3 gap-y-1">
                        {columns
                          .filter((c) => !c.hideInCards)
                          .map((column) => (
                            <Fragment key={column.key}>
                              <dt className="text-xs text-muted-foreground">{column.cardLabel ?? column.header}</dt>
                              <dd className={cn('min-w-0 break-words', column.align === 'num' && 'tabular-nums')}>{content(column, row)}</dd>
                            </Fragment>
                          ))}
                      </dl>
                      {expandable && (
                        <>
                          <div className="mt-2">{expandButton(row, 'w-auto px-2')}</div>
                          {expanded.has(rowKey(row)) && (
                            <div id={detailId(row)} className="mt-2 border-t border-border pt-2">
                              {expandable(row)}
                            </div>
                          )}
                        </>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          ))}
        </div>
        {more}
      </>
    )
  }

  const headClass = (top: string) => cn(sticky && 'sticky z-10 bg-card', sticky && top)
  const secondRow = headerGroups ? 'top-8' : 'top-0'

  return (
    <>
      <div ref={tableRef}>
        <Table
          aria-label={ariaLabel}
          data-fits={sticky && fits ? 'true' : 'false'}
          containerClass={sticky && fits ? 'max-lg:overflow-x-auto lg:overflow-visible lg:in-data-[slot=card]:overflow-x-auto' : 'overflow-x-auto'}
        >
          {caption && <TableCaption className="caption-top">{caption}</TableCaption>}
          <TableHeader>
            {headerGroups && (
              <TableRow className="hover:bg-transparent">
                {expandable && <TableHead className={cn('w-8', headClass('top-0'))} />}
                {headerGroups.map((group, i) => (
                  <TableHead key={i} colSpan={group.span} className={cn('text-center', headClass('top-0'))}>
                    {group.label}
                  </TableHead>
                ))}
              </TableRow>
            )}
            <TableRow className="hover:bg-transparent">
              {expandable && (
                <TableHead className={cn('w-8', headClass(secondRow))}>
                  <span className="sr-only">展开</span>
                </TableHead>
              )}
              {columns.map((column) => (
                <TableHead key={column.key} title={column.title} className={cn(alignClass(column), headClass(secondRow))}>
                  {column.header}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>
            {view.map(({ block, open, shown }) => (
              <Fragment key={block.key}>
                {block.label !== undefined && (
                  <TableRow className="bg-muted/50 hover:bg-muted/50">
                    <TableCell colSpan={columnCount} className={cn('py-1', block.muted && 'text-muted-foreground')}>
                      {groupLabel(block, open)}
                    </TableCell>
                  </TableRow>
                )}
                {shown.map((row) => (
                  <Fragment key={rowKey(row)}>
                    <TableRow className={cn(isMuted(row, block) && 'text-muted-foreground')} data-muted={isMuted(row, block) ? 'true' : undefined}>
                      {expandable && <TableCell className="w-8 py-0 pr-0">{expandButton(row)}</TableCell>}
                      {columns.map((column) => (
                        <TableCell key={column.key} className={alignClass(column)}>
                          {content(column, row)}
                        </TableCell>
                      ))}
                    </TableRow>
                    {expandable && expanded.has(rowKey(row)) && (
                      <TableRow className="bg-muted/30 hover:bg-muted/30">
                        <TableCell colSpan={columnCount} id={detailId(row)}>
                          {expandable(row)}
                        </TableCell>
                      </TableRow>
                    )}
                  </Fragment>
                ))}
              </Fragment>
            ))}
          </TableBody>
        </Table>
      </div>
      {more}
    </>
  )
}
