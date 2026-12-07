import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { fixture, mockApi } from '@/test/fixtures'
import { resetLayout } from '@/shell/layout'
import { App } from './App'

function open(hash: string) {
  window.history.replaceState(null, '', `/${hash}`)
  return render(<App />)
}

beforeEach(() => {
  localStorage.clear()
  resetLayout()
  document.documentElement.removeAttribute('data-theme')
  mockApi()
})
afterEach(() => vi.unstubAllGlobals())

// the top bar is the first header; the page headers inside <main> are not banners for a browser
const title = () => within(screen.getAllByRole('banner')[0]).getByRole('heading', { level: 1 })

describe('App', () => {
  it('shows the three-column shell at /', () => {
    open('')
    for (const id of ['shell-rail', 'shell-main', 'shell-drawer']) expect(screen.getByTestId(id)).toBeInTheDocument()
  })

  it('routes by the hash, whatever the path is', () => {
    open('somewhere/else#account')
    expect(title()).toHaveTextContent('账户')
  })

  it.each([
    ['#today', '今日'],
    ['#account', '账户'],
    ['#market', '行情'],
    ['#plans', '计划与持仓'],
    ['#plans/1', '计划与持仓'],
    ['#watch', '关注'],
    ['#watch/MSFT', '关注'],
    ['#retrospect', '复盘'],
    ['#backtest', '回测'],
    ['#jobs', '定时任务'],
  ])('names the view of %s', (hash, name) => {
    open(hash)
    expect(title()).toHaveTextContent(name)
  })

  it('treats an unknown address as the chat home', async () => {
    open('#nope')
    await waitFor(() => expect(title()).toHaveTextContent((fixture('GET_chats') as { chats: { title: string }[] }).chats[0].title))
  })

  it('follows the hash when a link is used, and shows the data session', async () => {
    open('#account')
    await userEvent.click(within(screen.getByRole('navigation', { name: '快捷入口' })).getByRole('link', { name: '复盘' }))
    await waitFor(() => expect(title()).toHaveTextContent('复盘'))
    const session = (fixture('GET_today') as { session: string }).session
    expect(await screen.findByText(`数据截至 ${session}`)).toBeInTheDocument()
  })

  it('opens the component gallery at #_ui', async () => {
    open('#_ui')
    expect(await screen.findByRole('heading', { name: '组件画廊' })).toBeInTheDocument()
    expect(screen.queryByTestId('shell-main')).not.toBeInTheDocument()
  })

  it('opens the settings sheet from the top bar', async () => {
    open('#account')
    await userEvent.click(screen.getByRole('button', { name: '设置' }))
    expect(await screen.findByRole('dialog', { name: '运行时与模型' })).toBeInTheDocument()
  })

  it('switches the theme from the shell and remembers it', async () => {
    open('#account')
    await userEvent.click(screen.getByRole('button', { name: '切换到深色' }))
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark')
    expect(localStorage.getItem('theme')).toBe('dark')
    await userEvent.click(await screen.findByRole('button', { name: '切换到浅色' }))
    expect(document.documentElement.getAttribute('data-theme')).toBe('light')
  })
})
