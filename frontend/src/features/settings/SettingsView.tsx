// Runtime, provider and model: the saved values, the options for each (or free input), and 保存.
import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { put } from '@/api/client'
import { loadErrorText, writeErrorText } from '@/api/errors'
import { invalidateAfter, useSettings, useSettingsOptions } from '@/api/queries'
import type { Settings, SettingsOptions } from '@/api/types'
import { DataBlock } from '@/components/domain/DataBlock'
import { Field } from '@/components/domain/Field'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { notify } from '@/components/ui/sonner'

const FIELDS = [
  ['runtime', '运行时'],
  ['provider', '提供方'],
  ['model', '模型'],
] as const
type Key = (typeof FIELDS)[number][0]

const AGY_PROVIDER = 'antigravity'

function providersFor(runtime: string, providers: string[]): string[] {
  if (runtime === 'agy') return providers.includes(AGY_PROVIDER) ? [AGY_PROVIDER] : []
  if (runtime === 'pi') return providers.filter((p) => p !== AGY_PROVIDER)
  return providers
}

type FormProps = { current: Settings; options: SettingsOptions; chatId: string | null; onSaved: () => void }

function SettingsForm({ current, options, chatId, onSaved }: FormProps) {
  const client = useQueryClient()
  const [draft, setDraft] = useState<Record<Key, string>>({
    runtime: current.runtime ?? '',
    provider: current.provider ?? '',
    model: current.model ?? '',
  })
  const [typed, setTyped] = useState<Record<Key, boolean>>({ runtime: false, provider: false, model: false })
  const [saving, setSaving] = useState(false)
  const inFlight = useRef(false)
  const itemsOf: Record<Key, string[]> = {
    runtime: options.runtimes,
    provider: providersFor(draft.runtime, options.providers),
    model: options.models[draft.provider] ?? [],
  }
  const ready = FIELDS.every(([key]) => draft[key].trim() !== '')

  /** Picking runtime or provider keeps dependent fields compatible. */
  const pick = (key: Key, value: string) =>
    setDraft((before) => {
      const next = { ...before, [key]: value }
      if (key === 'runtime') {
        if (value === 'agy') {
          next.provider = AGY_PROVIDER
          if (!(options.models[AGY_PROVIDER] ?? []).includes(before.model)) next.model = ''
        } else if (value === 'pi' && before.provider === AGY_PROVIDER) {
          next.provider = ''
          next.model = ''
        }
      } else if (key === 'provider' && !(options.models[value] ?? []).includes(before.model)) {
        next.model = ''
      }
      return next
    })

  async function save() {
    if (inFlight.current) return
    inFlight.current = true
    setSaving(true)
    try {
      await put('/api/settings', { ...draft })
      notify.success('设置已保存')
      invalidateAfter(client, 'settings', chatId)
      onSaved()
    } catch (cause) {
      notify.error(writeErrorText(cause))
    } finally {
      inFlight.current = false
      setSaving(false)
    }
  }

  return (
    <div className="grid gap-4">
      {FIELDS.map(([key, label]) => {
        const items = itemsOf[key]
        const set = (value: string) => setDraft((before) => ({ ...before, [key]: value }))
        return (
          <Field key={key} label={label} id={`settings-${key}`} required>
            {(field) => (
              <div className="flex items-center gap-2">
                {typed[key] || items.length === 0 ? (
                  <Input id={field.id} className="w-full" value={draft[key]} onChange={(event) => set(event.target.value)} />
                ) : (
                  <Select value={draft[key]} onValueChange={(value) => pick(key, value)}>
                    <SelectTrigger id={field.id} className="w-full">
                      {/* the saved value is written even when the list no longer has it */}
                      <SelectValue placeholder={`选择${label}`}>{draft[key]}</SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      {items.map((item) => (
                        <SelectItem key={item} value={item}>
                          {item}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
                {items.length > 0 && (
                  <Button size="sm" variant="link" onClick={() => setTyped((before) => ({ ...before, [key]: !before[key] }))}>
                    {typed[key] ? '从列表选择' : '直接输入'}
                  </Button>
                )}
              </div>
            )}
          </Field>
        )
      })}
      <Button variant="primary" busy={saving} disabled={!ready} onClick={() => void save()}>
        保存
      </Button>
    </div>
  )
}

export function SettingsView({ chatId = null, onSaved }: { chatId?: string | null; onSaved: () => void }) {
  const settings = useSettings()
  const options = useSettingsOptions()
  const failed = settings.error ?? options.error
  // wait for a fresh read after a save: the form takes its values once, when it appears
  const current = settings.isFetching ? undefined : settings.data
  if (!failed && current && options.data) return <SettingsForm current={current} options={options.data} chatId={chatId} onSaved={onSaved} />
  const retry = () => {
    void settings.refetch()
    void options.refetch()
  }
  return (
    <DataBlock state={failed ? 'error' : 'loading'} message={failed ? loadErrorText(failed) : undefined} onRetry={retry} skeleton="row" />
  )
}
