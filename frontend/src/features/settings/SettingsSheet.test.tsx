import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { notify } from '@/components/ui/sonner'
import { Button } from '@/components/ui/button'
import { mockApi, type Reply } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { SettingsSheet } from './SettingsSheet'

let success: ReturnType<typeof vi.spyOn>
let failure: ReturnType<typeof vi.spyOn>
beforeEach(() => {
  success = vi.spyOn(notify, 'success').mockImplementation(() => '')
  failure = vi.spyOn(notify, 'error').mockImplementation(() => '')
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function Harness() {
  const [open, setOpen] = useState(false)
  return (
    <>
      <Button onClick={() => setOpen(true)}>打开设置</Button>
      <SettingsSheet open={open} onOpenChange={setOpen} />
    </>
  )
}
const openSheet = () => userEvent.click(screen.getByRole('button', { name: '打开设置' }))
const box = (label: string) => screen.getByRole('combobox', { name: new RegExp(`^${label}`) })
const puts = (calls: { method: string; body: unknown }[]) => calls.filter((c) => c.method === 'PUT')

describe('settings sheet', () => {
  const OPTIONS = { runtimes: ['pi', 'fake'], providers: ['example', 'other'], models: { example: ['example-model'], other: ['other-model'] } }
  const answers = (settings: object) =>
    mockApi({ 'GET /api/settings': { status: 200, body: settings }, 'GET /api/settings/options': { status: 200, body: OPTIONS } })

  it('F3 当前值不在选项里时触发器写着它，没有值写占位', async () => {
    answers({ runtime: null, provider: 'example', model: 'retired-model' })
    renderWithClient(<Harness />)
    await openSheet()
    await waitFor(() => expect(box('模型')).toHaveTextContent('retired-model'))
    expect(box('运行时')).toHaveTextContent('选择运行时')
  })

  it('F3 换提供方后，新列表里没有的模型被清掉', async () => {
    answers({ runtime: 'fake', provider: 'example', model: 'example-model' })
    renderWithClient(<Harness />)
    await openSheet()
    await waitFor(() => expect(box('提供方')).toHaveTextContent('example'))
    await userEvent.click(box('提供方'))
    await userEvent.click(screen.getByRole('option', { name: 'other' }))
    expect(box('模型')).toHaveTextContent('选择模型')
    expect(screen.getByRole('button', { name: '保存' })).toBeDisabled()
  })

  it('reads the values and the options when it opens, not before', async () => {
    const api = mockApi()
    renderWithClient(<Harness />)
    expect(api.calls).toHaveLength(0)
    await openSheet()
    const sheet = screen.getByRole('dialog', { name: '运行时与模型' })
    expect(sheet).toHaveTextContent('保存后新开的对话与之后的简报用新设置；已有对话变为只读。')
    await waitFor(() => expect(box('运行时')).toHaveTextContent('fake'))
    expect(box('提供方')).toHaveTextContent('example')
    expect(box('模型')).toHaveTextContent('example-model')
    expect(api.urls().sort()).toEqual(['GET /api/settings', 'GET /api/settings/options'])
    await userEvent.click(box('运行时'))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['pi', 'fake'])
  })

  it('saves the chosen and typed values, says so, closes, and reads again next time', async () => {
    let saved = { runtime: 'fake', provider: 'example', model: 'example-model' }
    const api = mockApi({
      'GET /api/settings': () => ({ status: 200, body: saved }),
      'PUT /api/settings': (call) => {
        saved = call.body as typeof saved
        return { status: 200, body: saved }
      },
    })
    renderWithClient(<Harness />)
    await openSheet()
    await waitFor(() => expect(box('运行时')).toHaveTextContent('fake'))
    await userEvent.click(box('运行时'))
    await userEvent.click(screen.getByRole('option', { name: 'pi' }))
    // the third 直接输入 belongs to the model
    await userEvent.click(screen.getAllByRole('button', { name: '直接输入' })[2])
    const model = screen.getByRole('textbox', { name: /^模型/ })
    expect(model).toHaveValue('example-model')
    await userEvent.clear(model)
    const save = screen.getByRole('button', { name: '保存' })
    expect(save).toBeDisabled()
    await userEvent.type(model, 'next-model')
    expect(screen.getByRole('button', { name: '从列表选择' })).toBeInTheDocument()
    await userEvent.click(save)
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(puts(api.calls).map((c) => c.body)).toEqual([{ runtime: 'pi', provider: 'example', model: 'next-model' }])
    expect(success).toHaveBeenCalledWith('设置已保存')
    await openSheet()
    await waitFor(() => expect(box('运行时')).toHaveTextContent('pi'))
    expect(api.urls().filter((u) => u === 'GET /api/settings').length).toBeGreaterThan(1)
  })

  it('offers free input when there is nothing to choose from', async () => {
    mockApi({ 'GET /api/settings/options': { status: 200, body: { runtimes: ['pi'], providers: [], models: {} } } })
    renderWithClient(<Harness />)
    await openSheet()
    expect(await screen.findByRole('textbox', { name: /^提供方/ })).toHaveValue('example')
    expect(screen.getByRole('textbox', { name: /^模型/ })).toHaveValue('example-model')
    expect(screen.getAllByRole('button', { name: '直接输入' })).toHaveLength(1)
  })

  it('stays open and shows the reason when saving fails, and sends one request at a time', async () => {
    let release: (reply: Reply) => void = () => {}
    const api = mockApi({ 'PUT /api/settings': () => new Promise<Reply>((r) => (release = r)) })
    renderWithClient(<Harness />)
    await openSheet()
    await waitFor(() => expect(box('运行时')).toHaveTextContent('fake'))
    const save = screen.getByRole('button', { name: '保存' })
    await userEvent.dblClick(save)
    expect(puts(api.calls)).toHaveLength(1)
    expect(save).toBeDisabled()
    release({ status: 400, body: { error: 'unknown_runtime', detail: '没有这个运行时' } })
    await waitFor(() => expect(failure).toHaveBeenCalledWith('没有这个运行时'))
    expect(within(screen.getByRole('dialog')).getByRole('button', { name: '保存' })).toBeEnabled()
    expect(box('运行时')).toHaveTextContent('fake')
    expect(success).not.toHaveBeenCalled()
  })

  it('shows a failed load with a retry', async () => {
    let attempts = 0
    mockApi({
      'GET /api/settings': () =>
        ++attempts === 1
          ? { status: 502, body: { error: 'upstream_unavailable' } }
          : { status: 200, body: { runtime: 'pi', provider: 'example', model: 'example-model' } },
    })
    renderWithClient(<Harness />)
    await openSheet()
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
    await userEvent.click(screen.getByRole('button', { name: '重试' }))
    await waitFor(() => expect(box('运行时')).toHaveTextContent('pi'))
  })
})
