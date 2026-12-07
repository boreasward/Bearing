import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { LABELS, TONES, statusOf } from '@/lib/status'
import { ConfirmDialog } from './ConfirmDialog'
import { CutoffTime } from './CutoffTime'
import { DataBlock } from './DataBlock'
import { DataTable, type Column } from './DataTable'
import { Field } from './Field'
import { MetricValue } from './MetricValue'
import { PageHeader } from './PageHeader'
import { PlanLevels } from './PlanLevels'
import { SampleSize } from './SampleSize'
import { Section } from './Section'
import { StatusPill } from './StatusPill'

describe('status vocabulary', () => {
  it('labels every key of every domain', () => {
    for (const [domain, tones] of Object.entries(TONES)) {
      expect(Object.keys(LABELS[domain as keyof typeof LABELS]).sort()).toEqual(Object.keys(tones).sort())
    }
  })

  it('refuses an unknown key in development', () => {
    expect(() => statusOf('plan', 'nope')).toThrow('unknown status: plan.nope')
  })

  it('shows a dot and the words, with the tone in data attributes', () => {
    render(<StatusPill domain="plan" value="open" />)
    const pill = screen.getByText('已买入')
    expect(pill).toHaveAttribute('data-tone', 'success')
    expect(pill).toHaveAttribute('data-status', 'open')
  })
})

describe('DataBlock', () => {
  it('has a busy placeholder while loading', () => {
    render(<DataBlock state="loading">内容</DataBlock>)
    expect(screen.getByRole('status', { name: '加载中' })).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByText('内容')).not.toBeInTheDocument()
  })

  it('says why it is empty and what was not computed', () => {
    const { rerender } = render(<DataBlock state="empty" message="无持仓" />)
    expect(screen.getByText('无持仓')).toBeInTheDocument()
    rerender(<DataBlock state="not_computed" message="缺资金快照" />)
    expect(screen.getByText('缺资金快照')).toBeInTheDocument()
    expect(screen.getByText('没算')).toBeInTheDocument()
  })

  it('keeps the content when degraded and offers a retry on error', async () => {
    const retry = vi.fn()
    const { rerender } = render(
      <DataBlock state="degraded" message="部分日线缺失">
        内容
      </DataBlock>,
    )
    expect(screen.getByRole('alert')).toHaveTextContent('部分日线缺失')
    expect(screen.getByText('内容')).toBeInTheDocument()
    rerender(<DataBlock state="error" message="接口不可用" onRetry={retry} />)
    expect(screen.getByRole('alert')).toHaveTextContent('接口不可用')
    await userEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(retry).toHaveBeenCalledOnce()
  })
})

describe('numbers', () => {
  it('formats values, and says 没算 instead of a blank', () => {
    const { container, rerender } = render(<MetricValue value={0.0321} percent signed digits={1} tone="updown" />)
    expect(container).toHaveTextContent('+3.2%')
    expect(container.firstChild).toHaveClass('text-up')
    rerender(<MetricValue value={-0.001} />)
    expect(container).toHaveTextContent(/^0\.00$/)
    rerender(<MetricValue value={null} raw="-12.5" currency />)
    expect(container).toHaveTextContent('-$12.50')
    rerender(<MetricValue value={12} digits={0} unit="股" />)
    expect(container).toHaveTextContent('12 股')
    rerender(<MetricValue value={undefined} />)
    expect(container).toHaveTextContent('没算')
  })

  it('writes the price levels on one line', () => {
    const { container, rerender } = render(<PlanLevels low={95.1} high={97.3} stop={91.4} target1={null} shares={120} />)
    expect(container).toHaveTextContent('入场 $95.10–$97.30 · 止损 $91.40 · T1 没算 · 建议 120 股')
    rerender(<PlanLevels low={null} high={null} stop={null} target1={null} />)
    expect(container).toHaveTextContent(/^没算$/)
  })

  it('shows the cutoff in Beijing time, and the sample size with its warning', () => {
    const { container, rerender } = render(<CutoffTime at="2026-10-30T09:00:00+00:00" />)
    expect(container).toHaveTextContent('截止 2026-10-30 17:00:00 北京')
    rerender(<CutoffTime at={null} label="数据" />)
    expect(container).toHaveTextContent('数据 没算')
    rerender(<SampleSize n={3} />)
    expect(container).toHaveTextContent('n = 3样本不足')
  })
})

describe('page structure', () => {
  it('keeps heading levels and names sections', () => {
    render(
      <>
        <PageHeader title="账户" actions={<Button>记成交</Button>} meta={<span>口径</span>} />
        <Section title="持仓" level={3}>
          表
        </Section>
      </>,
    )
    expect(screen.getByRole('heading', { level: 2, name: '账户' })).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: '持仓' })).getByText('表')).toBeInTheDocument()
  })

  it('ties a field label, hint and error to its control', () => {
    render(
      <Field id="q" label="股数" hint="整数" error="必须大于零" required>
        {({ id, describedby, invalid }) => <input id={id} aria-describedby={describedby} aria-invalid={invalid} />}
      </Field>,
    )
    const input = screen.getByRole('textbox', { name: '股数' })
    expect(input).toHaveAccessibleDescription('整数 必须大于零')
    expect(screen.getByRole('alert')).toHaveTextContent('必须大于零')
  })

  it('pages a long table and mutes ended rows', async () => {
    type Row = { id: number; name: string; qty: string; ended: boolean }
    const columns: Column<Row>[] = [
      { key: 'name', header: '股票' },
      { key: 'qty', header: '股数', align: 'num' },
    ]
    const rows = Array.from({ length: 3 }, (_, i) => ({ id: i, name: `T${i}`, qty: '1.5', ended: i === 1 }))
    render(<DataTable columns={columns} rows={rows} rowKey={(r) => r.id} muted={(r) => r.ended} pageSize={2} ariaLabel="持仓" />)
    const table = screen.getByRole('table', { name: '持仓' })
    expect(within(table).getByText('T1').closest('tr')).toHaveAttribute('data-muted', 'true')
    expect(within(table).queryByText('T2')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '显示更多（还有 1 行）' }))
    expect(within(table).getByText('T2')).toBeInTheDocument()
  })
})

describe('ConfirmDialog', () => {
  function Harness({ onConfirm, busy }: { onConfirm: () => void; busy?: boolean }) {
    const [open, setOpen] = useState(false)
    return (
      <>
        <Button onClick={() => setOpen(true)}>作废</Button>
        <ConfirmDialog open={open} onOpenChange={setOpen} title="作废记录" consequence="写入后不能撤销" actionLabel="确认作废" busy={busy} onConfirm={onConfirm} />
      </>
    )
  }

  it('focuses cancel first, stays open after confirming and returns focus', async () => {
    const confirm = vi.fn()
    render(<Harness onConfirm={confirm} />)
    await userEvent.click(screen.getByRole('button', { name: '作废' }))
    const dialog = screen.getByRole('dialog', { name: '作废记录' })
    expect(dialog).toHaveAccessibleDescription('写入后不能撤销')
    expect(within(dialog).getByRole('button', { name: '取消' })).toHaveFocus()
    await userEvent.click(within(dialog).getByRole('button', { name: '确认作废' }))
    expect(confirm).toHaveBeenCalledOnce()
    expect(screen.getByRole('dialog')).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: '作废' })).toHaveFocus()
  })

  it('cannot be dismissed or confirmed again while busy', async () => {
    const confirm = vi.fn()
    render(<Harness onConfirm={confirm} busy />)
    await userEvent.click(screen.getByRole('button', { name: '作废' }))
    const action = screen.getByRole('button', { name: '确认作废' })
    expect(action).toBeDisabled()
    expect(action).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByRole('button', { name: '取消' })).toBeDisabled()
    await userEvent.keyboard('{Escape}')
    expect(screen.getByRole('dialog')).toBeInTheDocument()
  })
})
