// Static design guards over frontend/src, the React counterpart of tests/test_frontend_design_guards.py. Every guard
// blocks: there is no baseline and no per-file allowance.
import { describe, expect, it } from 'vitest'
import { findViolations } from './test/designGuards'

const modules = import.meta.glob('./**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<
  string,
  string
>
const sources = Object.entries(modules)
  .map(([path, text]) => [path.replace(/^\.\//, ''), text] as const)
  .filter(([path]) => !/\.test\.tsx?$/.test(path) && !path.startsWith('test/'))

/** The rule names that fire, in order, for a snippet placed in an ordinary page file. */
const rules = (text: string, path = 'shell/Page.tsx') => findViolations(path, text).map((v) => v.split(':')[0])

describe('design guards', () => {
  it('scans the real sources', () => {
    const paths = sources.map(([path]) => path)
    for (const known of ['App.tsx', 'main.tsx', 'shell/Shell.tsx', 'lib/theme.ts', 'components/ui/button.tsx']) {
      expect(paths).toContain(known)
    }
    expect(paths.some((path) => path.includes('.test.'))).toBe(false)
  })

  it('src/ has no violations', () => {
    expect(sources.flatMap(([path, text]) => findViolations(path, text))).toEqual([])
  })

  it('catches a palette class and names the file', () => {
    expect(findViolations('shell/Page.tsx', '<p className="text-red-600">x</p>')).toEqual([
      'raw-palette: text-red-600 (shell/Page.tsx)',
    ])
  })

  it.each([
    ['raw-palette', 'className="hover:bg-amber-700/50"', 1],
    ['raw-palette', 'className="md:from-blue-500 border-t-red-500 ring-offset-slate-100"', 3],
    ['black-white', 'className="bg-white text-black border-l-black fill-white"', 4],
    ['hex', "const c = '#26a69a'; const d = '#fff'; const e = '#ff000080'", 3],
    ['color-function', 'rgba(0,0,0,.5) hsl(10 20% 30%) oklch(0.5 0.1 20) rgb(1,2,3)', 4],
    ['emoji', '\u{2705} \u{1F680} \u{26A0}\u{FE0F} \u{23F0} \u{2B50}', 6],
    ['style-tag', '<style>{`.a{}`}</style>', 1],
    ['native-button', '<button type="button">x</button> <button\n className="a">', 2],
    ['native-dialog', 'window.confirm("x"); window?.alert(1); globalThis.prompt("y")', 3],
    ['native-dialog', 'prompt("y"); alert(2); if (confirm("sure?")) {} confirm( `z`)', 4],
    ['raw-html', '<div dangerouslySetInnerHTML={{ __html: body }} />', 1],
  ])('%s fires on %s', (rule, snippet, count) => {
    expect(rules(snippet)).toEqual(Array(count).fill(rule))
  })

  it.each([
    'className="text-up bg-muted border-border text-foreground bg-card text-whitespace border-t ring-2 shadow-md"',
    'href="#plan/12" href="#data" href="#discuss/ab" &#128512; &#x27; #_ui var(--up) color-mix(in oklab, red 20%, blue)',
    'href="#review/abc" href="#a-b" const rgbaLike = 1; frgb(1)',
    '① → ↗ ▲ ● ▼ — · … ×',
    '<styled-thing> style={{ width: 1 }}',
    '<Button>x</Button> <buttons> <button-group>',
    'notify.success("x"); confirmDialog(); this.alert(1); toast.alert(2); prompts(1); myprompt(1)',
    'function confirm() { go() } onClick={confirm} dialog.confirm("x"); x.confirm(1); confirm()',
  ])('stays quiet on %s', (snippet) => {
    expect(rules(snippet)).toEqual([])
  })

  it('allows a native button only in components/ui/button.tsx', () => {
    expect(rules('<button>', 'components/ui/button.tsx')).toEqual([])
    expect(rules('<button>', 'components/ui/dialog.tsx')).toEqual(['native-button'])
    expect(rules('<button>', 'features/today/button.tsx')).toEqual(['native-button'])
  })

  it('leaves the generated components in components/ui to their own styling otherwise', () => {
    expect(rules('className="bg-black/50"', 'components/ui/dialog.tsx')).toEqual([])
  })
})
