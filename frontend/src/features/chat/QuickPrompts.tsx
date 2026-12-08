import { Button } from '@/components/ui/button'

const PROMPTS = [
  ['昨天市场热度', '昨天的市场热度怎么样？'],
  ['今日操作', '今天我要做什么？'],
  ['持仓怎么样', '持仓现在什么情况？'],
  ['待入场名单', '待入场的计划有哪些？'],
  ['关注名单今天', '关注名单里今天有什么信号？'],
]

export function QuickPrompts({ onSend, disabled = false }: { onSend: (text: string) => void; disabled?: boolean }) {
  return (
    <div className="flex flex-wrap gap-1" role="group" aria-label="快捷提问">
      {PROMPTS.map(([label, text]) => (
        <Button key={label} size="sm" variant="outline" disabled={disabled} onClick={() => onSend(text)}>
          {label}
        </Button>
      ))}
    </div>
  )
}
