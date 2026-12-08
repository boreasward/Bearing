// The development gallery (#_ui): every component of docs/design-system.md §6.1 and §6.2, each block tagged with
// data-component so the test can hold the gallery and the standard to the same list.
import { Moon, Sun } from 'lucide-react'
import { useId, useState, useSyncExternalStore, type ReactNode } from 'react'
import { CalcVersion } from '@/components/domain/CalcVersion'
import { ConfirmDialog } from '@/components/domain/ConfirmDialog'
import { CutoffTime } from '@/components/domain/CutoffTime'
import { DataBlock } from '@/components/domain/DataBlock'
import { ErrorBoundary } from '@/components/domain/ErrorBoundary'
import { DataTable, type Column } from '@/components/domain/DataTable'
import { Field } from '@/components/domain/Field'
import { Icon } from '@/components/domain/Icon'
import { ICONS, type IconName } from '@/components/domain/icons'
import { MetricValue } from '@/components/domain/MetricValue'
import { PageHeader } from '@/components/domain/PageHeader'
import { PlanLevels } from '@/components/domain/PlanLevels'
import { RefLink } from '@/components/domain/RefLink'
import { SampleSize } from '@/components/domain/SampleSize'
import { Section } from '@/components/domain/Section'
import { SourceBadge } from '@/components/domain/SourceBadge'
import { StatusPill } from '@/components/domain/StatusPill'
import { TabNav } from '@/components/domain/TabNav'
import { VersionChip } from '@/components/domain/VersionChip'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { notify, Toaster } from '@/components/ui/sonner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from '@/components/ui/tooltip'
import { TONES, type StatusDomain } from '@/lib/status'
import { getTheme, onThemeChange, toggleTheme } from '@/lib/theme'

const TOKENS = [
  'bg-background', 'bg-card', 'bg-popover', 'bg-muted', 'bg-primary', 'bg-destructive', 'bg-success', 'bg-warn', 'bg-info',
  'bg-running', 'bg-neutral', 'bg-up', 'bg-down', 'bg-border', 'bg-input', 'bg-ring',
]

function Block({ title, components, children }: { title: string; components?: string; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} data-component={components} className="grid gap-3">
      <h2 id={id} className="font-serif text-lg font-semibold">
        {title}
      </h2>
      {children}
    </section>
  )
}

type Row = { ticker: string; shares: string; ended: boolean }

const ROWS: Row[] = [
  { ticker: 'AAPL', shares: '40', ended: false },
  { ticker: 'MSFT', shares: '12', ended: true },
]

const COLUMNS: Column<Row>[] = [
  { key: 'ticker', header: '股票' },
  { key: 'shares', header: '股数', align: 'num' },
]

function Confirm() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button variant="destructive" size="sm" onClick={() => setOpen(true)}>
        作废成交
      </Button>
      <ConfirmDialog
        open={open}
        onOpenChange={setOpen}
        title="作废这笔成交？"
        consequence="账本会追加一条作废记录。"
        actionLabel="作废"
        destructive
        onConfirm={() => setOpen(false)}
      />
    </>
  )
}

export function UiGallery() {
  const dark = useSyncExternalStore(onThemeChange, getTheme) === 'dark'
  return (
    <TooltipProvider>
      <main className="mx-auto grid h-dvh w-full max-w-4xl content-start gap-8 overflow-auto p-6">
        <PageHeader
          title="组件画廊"
          level={1}
          actions={
            <Button size="sm" onClick={toggleTheme}>
              {dark ? <Sun aria-hidden /> : <Moon aria-hidden />}
              {dark ? '切换到浅色' : '切换到深色'}
            </Button>
          }
        />

        <Block title="令牌">
          <ul className="flex flex-wrap gap-3">
            {TOKENS.map((token) => (
              <li key={token} className="grid justify-items-center gap-1">
                <span className={`${token} size-10 rounded-md border border-border`} />
                <code className="font-mono text-xs">{token.slice(3)}</code>
              </li>
            ))}
          </ul>
        </Block>

        <Block title="按钮与徽标" components="Button Badge">
          <div className="flex flex-wrap items-center gap-2">
            <Button variant="primary">主要动作</Button>
            <Button>次要动作</Button>
            <Button variant="ghost">幽灵</Button>
            <Button variant="link">链接式</Button>
            <Button variant="destructive">危险</Button>
            <Button busy busyText="提交中">
              提交
            </Button>
            <Badge>中性徽标</Badge>
          </div>
        </Block>

        <Block title="表格" components="DataTable Table">
          <DataTable columns={COLUMNS} rows={ROWS} rowKey={(r) => r.ticker} muted={(r) => r.ended} ariaLabel="示例持仓" cards="narrow" expandable={(r) => <p className="text-sm">{r.ticker} 的详情</p>} />
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>底层表格</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <TableCell>一行</TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </Block>

        <Block title="对话框与抽屉" components="ConfirmDialog Dialog Sheet">
          <div className="flex gap-2">
            <Confirm />
            <Sheet>
              <SheetTrigger asChild>
                <Button size="sm">打开抽屉</Button>
              </SheetTrigger>
              <SheetContent>
                <SheetTitle className="font-serif text-base font-semibold">抽屉</SheetTitle>
                <SheetDescription className="text-sm text-muted-foreground">右侧抽屉的内容。</SheetDescription>
              </SheetContent>
            </Sheet>
          </div>
        </Block>

        <Block title="页签" components="Tabs TabNav">
          <Tabs defaultValue="a">
            <TabsList>
              <TabsTrigger value="a">概览</TabsTrigger>
              <TabsTrigger value="b">明细</TabsTrigger>
            </TabsList>
            <TabsContent value="a">概览内容</TabsContent>
            <TabsContent value="b">明细内容</TabsContent>
          </Tabs>
          <TabNav label="示例分区" items={[{ href: '#_ui', label: '当前页', current: true }, { href: '#_ui/2', label: '另一页', current: false, badge: 2, badgeLabel: '待审定 2 张' }]} />
        </Block>

        <Block title="表单" components="Field Input Textarea Select Label">
          <Field id="g-shares" label="股数" hint="整数" required>
            {({ id, describedby }) => <Input id={id} aria-describedby={describedby} inputMode="decimal" className="text-right" />}
          </Field>
          <Field id="g-note" label="备注">
            {({ id }) => <Textarea id={id} />}
          </Field>
          <div className="grid gap-1.5">
            <Label htmlFor="g-side">方向</Label>
            <Select defaultValue="buy">
              <SelectTrigger id="g-side">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="buy">买入</SelectItem>
                <SelectItem value="sell">卖出</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </Block>

        <Block title="提示与浮层" components="Tooltip Popover Toast">
          <div className="flex flex-wrap gap-2">
            <Tooltip>
              <TooltipTrigger asChild>
                <Button size="sm">悬停提示</Button>
              </TooltipTrigger>
              <TooltipContent>图标按钮的说明</TooltipContent>
            </Tooltip>
            <Popover>
              <PopoverTrigger asChild>
                <Button size="sm">就地浮层</Button>
              </PopoverTrigger>
              <PopoverContent>浮层内容</PopoverContent>
            </Popover>
            <Button size="sm" onClick={() => notify.success('已记录成交')}>
              成功轻提示
            </Button>
            <Button size="sm" onClick={() => notify.error('接口暂时不可用')}>
              失败轻提示
            </Button>
          </div>
          <Toaster />
        </Block>

        <Block title="折叠" components="Collapsible">
          <Collapsible>
            <CollapsibleTrigger asChild>
              <Button variant="link">已结束（2）</Button>
            </CollapsibleTrigger>
            <CollapsibleContent>折叠起来的内容</CollapsibleContent>
          </Collapsible>
        </Block>

        <Block title="提示条、骨架、分隔与卡片" components="Alert Skeleton Separator Card">
          <Alert>
            <AlertTitle>说明</AlertTitle>
            <AlertDescription>一般提示。</AlertDescription>
          </Alert>
          <Alert variant="warn">
            <AlertDescription>部分日线缺失。</AlertDescription>
          </Alert>
          <Skeleton className="h-4 w-40" />
          <Separator />
          <Card>
            <CardHeader>
              <CardTitle>账户</CardTitle>
              <CardDescription>一类数据一张卡</CardDescription>
            </CardHeader>
            <CardContent>卡片内容</CardContent>
          </Card>
        </Block>

        <Block title="状态词汇" components="StatusPill">
          <dl className="grid gap-2">
            {Object.entries(TONES).map(([domain, tones]) => (
              <div key={domain} className="grid gap-1">
                <dt className="font-mono text-xs text-muted-foreground">{domain}</dt>
                <dd className="flex flex-wrap gap-1.5">
                  {Object.keys(tones).map((key) => (
                    <StatusPill key={key} domain={domain as StatusDomain} value={key} title={`${domain}.${key}`} />
                  ))}
                </dd>
              </div>
            ))}
          </dl>
        </Block>

        <Block title="领域原语" components="VersionChip CutoffTime SampleSize CalcVersion MetricValue PlanLevels RefLink SourceBadge">
          <div className="flex flex-wrap items-center gap-3 text-sm">
            <VersionChip version={2} latest={3} />
            <CutoffTime at="2026-10-30T09:00:00+00:00" />
            <SampleSize n={3} />
            <CalcVersion version="review-8" />
            <MetricValue value={0.032} percent signed tone="updown" />
            <MetricValue value={null} />
            <PlanLevels low={95.1} high={97.3} stop={91.4} target1={104.7} shares={120} />
            <RefLink reference="call:12" onCall={() => {}} />
            <SourceBadge source="yahoo" fallback />
          </div>
        </Block>

        <Block title="数据块五态" components="DataBlock">
          <DataBlock state="loading" skeleton="row" />
          <DataBlock state="empty" message="无持仓" />
          <DataBlock state="not_computed" message="缺资金快照，未计算股数" />
          <DataBlock state="degraded">内容照常显示</DataBlock>
          <DataBlock state="error" onRetry={() => {}} />
        </Block>

        <Block title="错误边界" components="ErrorBoundary">
          <ErrorBoundary>
            <p className="text-sm">里面的内容渲染出错时，这里换成中文说明与「重试」，外面照常。</p>
          </ErrorBoundary>
        </Block>

        <Block title="页头与分段" components="PageHeader Section">
          <PageHeader title="AAPL 计划" level={3} meta={<CalcVersion version="plan-5" />} />
          <Section title="入场条件" level={4} description="按规则基线计算">
            <p className="text-sm">分段内容</p>
          </Section>
        </Block>

        <Block title="图标" components="Icon">
          <ul className="flex flex-wrap gap-3">
            {(Object.keys(ICONS) as IconName[]).map((name) => (
              <li key={name} className="grid justify-items-center gap-1">
                <Icon name={name} size={20} />
                <code className="font-mono text-xs">{name}</code>
              </li>
            ))}
          </ul>
        </Block>
      </main>
    </TooltipProvider>
  )
}
