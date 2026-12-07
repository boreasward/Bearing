import { render, screen } from '@testing-library/react'
import { UiGallery } from './UiGallery'

// The standard lives outside the Vite root, so it is read with Node's fs (the app program has no node types).
declare const process: { cwd(): string; getBuiltinModule(id: 'node:fs'): { readFileSync(path: string, encoding: 'utf-8'): string } }
const standard = process.getBuiltinModule('node:fs').readFileSync(`${process.cwd()}/../docs/design-system.md`, 'utf-8')

/** The component names in the first column of the tables of design-system.md §6.1 and §6.2. */
function listed(): string[] {
  const part = standard.slice(standard.indexOf('### 6.1 '), standard.indexOf('### 6.2.1 '))
  const names = part
    .split('\n')
    .filter((line) => line.startsWith('| `'))
    .flatMap((line) => [...line.split(' | ')[0].matchAll(/`([A-Za-z]+)`/g)].map((m) => m[1]))
  return [...new Set(names)].sort()
}

describe('component gallery', () => {
  it('shows exactly the components of the design standard', () => {
    const { container } = render(<UiGallery />)
    const shown = [...container.querySelectorAll('[data-component]')].flatMap((el) => el.getAttribute('data-component')!.split(' '))
    expect(listed().length).toBeGreaterThan(30)
    expect([...new Set(shown)].sort()).toEqual(listed())
  })

  it('has the tokens, the status vocabulary, the five states and the icons', () => {
    render(<UiGallery />)
    for (const name of ['令牌', '状态词汇', '数据块五态', '图标']) {
      expect(screen.getByRole('region', { name })).toBeInTheDocument()
    }
    for (const label of ['加载中', '无持仓', '缺资金快照，未计算股数', '部分数据不全', '加载失败']) {
      expect(screen.queryAllByText(label, { exact: false }).length + screen.queryAllByLabelText(label).length).toBeGreaterThan(0)
    }
    expect(screen.getByRole('button', { name: /切换到(浅色|深色)/ })).toBeInTheDocument()
  })
})
