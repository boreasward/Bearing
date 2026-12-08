import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { fixture, mockApi } from '@/test/fixtures'
import { reportAction } from '@/features/chat/actions'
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

describe('chat in the shell', () => {
  const box = () => screen.findByRole('textbox', { name: '提问' })
  const ID = '00000000-0000-4000-8000-000000000001'
  beforeEach(() => {
    const chats = fixture<{ chats: Record<string, unknown>[] }>('GET_chats')
    chats.chats[0].chat_id = ID
    mockApi({ 'GET /api/chats': { status: 200, body: chats } })
  })

  it('brings a plan from the side panel into the question and puts the cursor there', async () => {
    open('#account') // the dashboard panel is open by default
    const buttons = await within(screen.getByTestId('shell-drawer')).findAllByRole('button', { name: '带进对话' })
    await userEvent.click(buttons[0])
    await waitFor(async () => expect(await box()).toHaveFocus())
    expect(window.location.hash).toBe(`#chat/${ID}`)
    expect(screen.getByRole('button', { name: /^移除 / })).toBeInTheDocument()
  })

  it('brings a row of a page into the question the same way', async () => {
    open('#account')
    const table = await within(screen.getByTestId('shell-main')).findByRole('table', { name: '持仓' })
    await userEvent.click(within(table).getAllByRole('button', { name: '带进对话' })[0])
    await waitFor(async () => expect(await box()).toHaveFocus())
    expect(window.location.hash).toBe(`#chat/${ID}`)
    expect(screen.getByRole('button', { name: /^移除 AAA/ })).toBeInTheDocument()
  })

  it('goes to the question on Cmd+K from any page', async () => {
    open('#account')
    await userEvent.keyboard('{Meta>}k{/Meta}')
    await waitFor(async () => expect(await box()).toHaveFocus())
  })

  it('says in the conversation what was written on a page', async () => {
    open('')
    await box()
    await waitFor(() => expect(screen.getByRole('article', { name: '助手回合' })).toBeInTheDocument())
    act(() => reportAction('已记录出入金'))
    expect(screen.getByText('已记录出入金', { selector: 'p' })).toBeInTheDocument()
  })
})
