import { Sheet, SheetContent, SheetDescription, SheetTitle } from '@/components/ui/sheet'
import { SettingsView } from './SettingsView'

export function SettingsSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent>
        <SheetTitle className="font-serif text-base font-semibold">运行时与模型</SheetTitle>
        <SheetDescription className="text-sm text-muted-foreground">保存后新开的对话与之后的简报用新设置；已有对话变为只读。</SheetDescription>
        <SettingsView onSaved={() => onOpenChange(false)} />
      </SheetContent>
    </Sheet>
  )
}
