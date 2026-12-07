// The saved runtime settings and what can be chosen.
import { loadErrorText } from '@/api/errors'
import { useSettings, useSettingsOptions } from '@/api/queries'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'

export function SettingsView() {
  const settings = useSettings()
  const options = useSettingsOptions()
  const failed = settings.error ?? options.error
  const state: BlockState = failed ? 'error' : settings.data && options.data ? 'ready' : 'loading'
  const retry = () => {
    void settings.refetch()
    void options.refetch()
  }
  const current = settings.data
  const rows = current && options.data
    ? [
        ['运行时', current.runtime, options.data.runtimes],
        ['提供方', current.provider, options.data.providers],
        ['模型', current.model, options.data.models[current.provider ?? ''] ?? []],
      ] as const
    : []
  return (
    <DataBlock state={state} message={failed ? loadErrorText(failed) : undefined} onRetry={retry} skeleton="row">
      <dl className="grid gap-3 text-sm">
        {rows.map(([label, value, items]) => (
          <div key={label} className="grid gap-0.5">
            <dt className="font-medium">{label}</dt>
            <dd aria-label={`当前${label}`}>{value ?? '未设置'}</dd>
            <dd aria-label={`可选${label}`} className="text-xs text-muted-foreground">
              可选：{items.join('、') || '无'}
            </dd>
          </div>
        ))}
      </dl>
    </DataBlock>
  )
}
