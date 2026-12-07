import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { toolsByGroup } from './tool-catalog'

const GROUPS = toolsByGroup()
const COUNT = GROUPS.reduce((count, group) => count + group.tools.length, 0)

/** A read-only list of what the assistant can call. */
export function ToolsPane() {
  return (
    <div className="grid min-w-0 gap-4 text-sm">
      <p className="text-xs text-muted-foreground">{`助手在对话里能调用的 ${COUNT} 个工具`}</p>
      {GROUPS.map((group) => (
        <Collapsible key={group.key} defaultOpen className="grid min-w-0 justify-items-start">
          <CollapsibleTrigger asChild>
            <Button variant="link" size="sm">{`${group.label} · ${group.tools.length}`}</Button>
          </CollapsibleTrigger>
          <CollapsibleContent className="min-w-0 pt-2">
            <ul className="grid min-w-0 gap-3">
              {group.tools.map((tool) => (
                <li key={tool.name} className="grid min-w-0 gap-1 border-b pb-2 last:border-b-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                    <span className="font-medium">{tool.label}</span>
                    <code className="text-xs break-all text-muted-foreground">{tool.name}</code>
                    {tool.write !== 'none' && <StatusPill domain="tool_write" value={tool.write} />}
                  </div>
                  <p className="min-w-0 text-xs break-words whitespace-normal text-muted-foreground">{tool.summary}</p>
                </li>
              ))}
            </ul>
          </CollapsibleContent>
        </Collapsible>
      ))}
    </div>
  )
}
