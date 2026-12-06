import { Moon, Sun } from 'lucide-react'
import { useSyncExternalStore } from 'react'
import { Button } from '@/components/ui/button'
import { getTheme, onThemeChange, toggleTheme } from '@/lib/theme'

function ThemeSwitch() {
  const dark = useSyncExternalStore(onThemeChange, getTheme) === 'dark'
  const label = dark ? '切换到浅色' : '切换到深色'
  const Icon = dark ? Sun : Moon
  return (
    <Button variant="ghost" size="sm" className="justify-start" onClick={toggleTheme}>
      <Icon aria-hidden />
      {label}
    </Button>
  )
}

/** The three-column workbench: left rail, main area, drawer. Phase 1 fills them with the real pages. */
export function Shell() {
  return (
    <div className="grid h-dvh grid-cols-[minmax(9rem,14rem)_minmax(0,1fr)_minmax(0,20rem)] bg-background text-foreground">
      <nav data-testid="shell-rail" aria-label="导航" className="flex min-h-0 flex-col gap-2 border-r bg-card p-3">
        <p className="font-serif text-lg">投资助手</p>
        <p className="text-xs text-muted-foreground">导航在第 1 期加入</p>
        <div className="mt-auto flex flex-col">
          <ThemeSwitch />
        </div>
      </nav>
      <main data-testid="shell-main" className="min-h-0 min-w-0 overflow-auto p-6">
        <h1 className="font-serif text-xl">新版页面建设中</h1>
        <p className="mt-2 text-muted-foreground">这里是 v4 迁移的 React 空壳。现有页面与功能仍在 Python 版。</p>
      </main>
      <aside data-testid="shell-drawer" aria-label="抽屉" className="min-h-0 overflow-auto border-l bg-card p-3">
        <p className="text-xs text-muted-foreground">抽屉在第 1 期加入</p>
      </aside>
    </div>
  )
}
