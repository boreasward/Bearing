import { Sheet, SheetContent, SheetDescription, SheetTitle } from '@/components/ui/sheet'
import { SettingsView } from './SettingsView'

type Props = { open: boolean; onOpenChange: (open: boolean) => void; chatId?: string | null }

export function SettingsSheet({ open, onOpenChange, chatId = null }: Props) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent>
        <SheetTitle className="font-serif text-base font-semibold">运行时与模型</SheetTitle>
        <SheetDescription className="text-sm text-muted-foreground">保存后新开的对话与之后的简报用新设置；已有对话变为只读。</SheetDescription>
        <SettingsView chatId={chatId} onSaved={() => onOpenChange(false)} />
      </SheetContent>
    </Sheet>
  )
}
