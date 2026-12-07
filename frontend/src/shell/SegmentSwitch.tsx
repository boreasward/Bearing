import { Icon } from '@/components/domain/Icon'
import type { IconName } from '@/components/domain/icons'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { setSegment, useLayout, type NavSegment } from './layout'

const SEGMENTS: { value: NavSegment; label: string; icon: IconName }[] = [
  { value: 'quick', label: '快捷入口', icon: 'layout-grid' },
  { value: 'chats', label: '对话', icon: 'message-circle' },
]

export function SegmentSwitch() {
  const { navCollapsed, navSegment } = useLayout()
  return (
    <div className={navCollapsed ? 'flex flex-col gap-1' : 'flex items-center gap-1'} aria-label="导航分段">
      {SEGMENTS.map((segment) => (
        <Button
          key={segment.value}
          variant="ghost"
          size="icon"
          aria-label={segment.label}
          title={segment.label}
          aria-pressed={navSegment === segment.value}
          className={cn(navSegment === segment.value && 'bg-muted', !navCollapsed && 'w-auto px-1')}
          onClick={() => setSegment(segment.value)}
        >
          <Icon name={segment.icon} />
          {!navCollapsed && <span>{segment.label}</span>}
        </Button>
      ))}
    </div>
  )
}
