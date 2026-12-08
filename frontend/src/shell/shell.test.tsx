import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ChatListItem } from '@/api/types'
import { resetLayout, toggleDrawer } from './layout'
import { Shell } from './Shell'

function media(narrow: boolean) {
  const matchMedia = vi.fn((query: string) => ({
    matches: narrow && query === '(max-width: 1023px)',
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    addListener: vi.fn(),
    removeListener: vi.fn(),
  }))
  vi.stubGlobal('matchMedia', matchMedia)
  return matchMedia
}

const chat = (chat_id: string, last_message_at: string, title = ''): ChatListItem => ({
  chat_id,
  title,
  last_message_at,
  created_at: '2026-01-01T00:00:00Z',
  read_only: chat_id === 'old',
  model: '',
})

const props = () => ({
  title: '新对话',
  session: null as string | null,
  counts: { actions: 2, holdings: 3, pending: 4, signals: 5 },
  chats: [chat('today', '2026-11-09T16:30:00Z', '今天的对话'), chat('week', '2026-11-08T16:00:00Z', '本周的对话'), chat('old', '2026-11-01T12:00:00Z')],
  currentChatId: 'today',
  route: { kind: 'view', view: 'account', id: null } as const,
  onOpenSettings: vi.fn(),
  onNewChat: vi.fn(),
  onOpenChat: vi.fn(),
  onBring: vi.fn(),
  drawerPane: (pane: string) => <p>侧览 {pane}</p>,
  children: <div>中间区域</div>,
})

beforeEach(() => {
  localStorage.clear()
  resetLayout()
  media(false)
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('workbench shell', () => {
  it('has the eight entries in order, with counts and the current one marked', () => {
    render(<Shell {...props()} />)
    const nav = screen.getByRole('navigation', { name: '快捷入口' })
    const links = within(nav).getAllByRole('link')
    expect(links.map((a) => a.getAttribute('href'))).toEqual(['#today', '#account', '#market', '#plans', '#watch', '#retrospect', '#backtest', '#jobs'])
    expect(links.map((a) => a.getAttribute('aria-label'))).toEqual(['今日', '账户', '行情', '计划与持仓', '关注', '复盘', '回测', '定时任务'])
    expect(within(nav).getByRole('link', { name: '账户' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByLabelText('今日 2 项')).toHaveTextContent('2')
    expect(screen.getByLabelText('计划与持仓 7 项')).toHaveTextContent('7')
    expect(screen.getByLabelText('关注 5 项')).toHaveTextContent('5')
    expect(screen.getByText('中间区域')).toBeInTheDocument()
    expect(screen.getByText('还没有运行记录')).toBeInTheDocument()
  })

  it('groups the chats by Beijing dates', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-10T04:00:00Z'))
    render(<Shell {...props()} />)
    await userEvent.click(screen.getByRole('button', { name: '对话' }))
    expect(screen.getByRole('button', { name: '对话' })).toHaveAttribute('aria-pressed', 'true')
    expect(within(screen.getByRole('region', { name: '今天' })).getByRole('link', { name: '今天的对话' })).toHaveAttribute('aria-current', 'page')
    expect(within(screen.getByRole('region', { name: '本周' })).getByRole('link', { name: '本周的对话' })).toBeInTheDocument()
    expect(within(screen.getByRole('region', { name: '更早' })).getByRole('link', { name: /新对话/ })).toHaveAttribute('href', '#chat/old')
    expect(screen.getByText('只读')).toBeInTheDocument()
    expect(localStorage.getItem('ws.nav.segment')).toBe('chats')
  })

  it('starts a chat from the left rail, also when it is collapsed', async () => {
    const given = props()
    render(<Shell {...given} />)
    await userEvent.click(screen.getByRole('button', { name: '对话' }))
    await userEvent.click(screen.getByRole('button', { name: '新开对话' }))
    await userEvent.click(screen.getByRole('button', { name: '折叠左栏' }))
    await userEvent.click(screen.getByRole('button', { name: '新开对话' }))
    expect(given.onNewChat).toHaveBeenCalledTimes(2)
  })

  it.each([
    ['Cmd', { metaKey: true }],
    ['Ctrl', { ctrlKey: true }],
  ])('opens the chat on %s+K', (_, modifier) => {
    const given = props()
    render(<Shell {...given} />)
    act(() => toggleDrawer('dash'))
    const event = new KeyboardEvent('keydown', { key: 'k', cancelable: true, ...modifier })
    act(() => void window.dispatchEvent(event))
    expect(given.onOpenChat).toHaveBeenCalledTimes(1)
    expect(event.defaultPrevented).toBe(true)
  })

  it('collapses to labelled icons and dots, and remembers it', async () => {
    render(<Shell {...props()} />)
    await userEvent.click(screen.getByRole('button', { name: '折叠左栏' }))
    expect(screen.getByRole('button', { name: '展开左栏' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('link', { name: '账户' })).toHaveTextContent(/^$/)
    expect(screen.getByLabelText('今日 2 项')).toHaveTextContent(/^$/)
    expect(localStorage.getItem('ws.nav.collapsed')).toBe('1')
  })

  it('toggles one side panel at a time and keeps the choice', async () => {
    const input = props()
    render(<Shell {...input} session="2026-11-06" />)
    expect(screen.getByText('数据截至 2026-11-06')).toBeInTheDocument()
    const top = screen.getByRole('banner')
    const names = within(top).getAllByRole('button').map((b) => b.getAttribute('aria-label'))
    expect(names).toEqual(['仪表', '行情', '定时任务', '工具', '设置'])
    expect(screen.getByRole('heading', { name: '仪表' })).toBeInTheDocument()
    await userEvent.click(within(top).getByRole('button', { name: '工具' }))
    expect(screen.getByText('侧览 tools')).toBeInTheDocument()
    expect(within(top).getByRole('button', { name: '工具' })).toHaveAttribute('aria-pressed', 'true')
    expect(within(top).getByRole('button', { name: '仪表' })).toHaveAttribute('aria-pressed', 'false')
    await userEvent.click(within(top).getByRole('button', { name: '工具' }))
    expect(localStorage.getItem('ws.drawer')).toBe('closed')
    expect(screen.getByTestId('shell-drawer')).not.toBeVisible()
    await userEvent.click(within(top).getByRole('button', { name: '设置' }))
    expect(input.onOpenSettings).toHaveBeenCalledOnce()
  })

  it('uses sheets from the two sides below 1024px and gives the focus back', async () => {
    const matchMedia = media(true)
    localStorage.setItem('ws.drawer', 'closed')
    resetLayout()
    render(<Shell {...props()} />)
    expect(matchMedia).toHaveBeenCalledWith('(max-width: 1023px)')
    expect(screen.queryByTestId('shell-rail')).not.toBeInTheDocument()
    const menu = screen.getByRole('button', { name: '打开左栏' })
    await userEvent.click(menu)
    expect(screen.getByRole('dialog', { name: '导航' })).toHaveAttribute('data-side', 'left')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(menu).toHaveFocus())
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    act(() => toggleDrawer('market'))
    expect(screen.getByRole('dialog', { name: '行情侧览' })).toHaveAttribute('data-side', 'right')
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(localStorage.getItem('ws.drawer')).toBe('closed')

    await userEvent.click(menu)
    await userEvent.click(within(screen.getByRole('dialog', { name: '导航' })).getByRole('link', { name: '今日' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
