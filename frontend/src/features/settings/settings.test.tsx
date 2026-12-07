import { screen } from '@testing-library/react'
import { mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { SettingsView } from './SettingsView'

afterEach(() => vi.unstubAllGlobals())

describe('settings view', () => {
  it('shows the saved values and what can be chosen', async () => {
    const api = mockApi()
    renderWithClient(<SettingsView />)
    expect(await screen.findByLabelText('当前运行时')).toHaveTextContent('fake')
    expect(screen.getByLabelText('当前提供方')).toHaveTextContent('example')
    expect(screen.getByLabelText('当前模型')).toHaveTextContent('example-model')
    expect(screen.getByLabelText('可选运行时')).toHaveTextContent('pi、fake')
    expect(screen.getByLabelText('可选提供方')).toHaveTextContent('example')
    expect(screen.getByLabelText('可选模型')).toHaveTextContent('example-model')
    expect(api.calls.every((c) => c.method === 'GET')).toBe(true)
  })

  it('shows a failure with a retry', async () => {
    mockApi({ 'GET /api/settings': { status: 502, body: { error: 'upstream_unavailable' } } })
    renderWithClient(<SettingsView />)
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })
})
