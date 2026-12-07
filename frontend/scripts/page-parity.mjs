// 页面对照：同一份数据上，旧页面（web/，Python 提供）与新页面（frontend/，经 gateway）显示的数字与文字。
//
//   node scripts/page-parity.mjs --old http://127.0.0.1:8798 --new http://127.0.0.1:8790 \
//     --plan 1 --chat <chat id> --out ../.local/parity
//
// 用系统 Chrome 的无头模式（DevTools 协议，不装依赖）逐页取中栏与顶栏的可见文本，另取右侧四个面板与设置面板
// （左栏不比），按页比较数字、中文片段与代码的多重集合。两边只读：脚本不提交任何表单。差异非零时退出码 1。
import { spawn } from 'node:child_process'
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'

const args = Object.fromEntries(process.argv.slice(2).reduce((out, word, i, all) => (word.startsWith('--') ? [...out, [word.slice(2), all[i + 1]]] : out), []))
const { old: oldBase, new: newBase, plan, chat } = args
const out = resolve(args.out ?? '../.local/parity')
const chrome = args.chrome ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
if (!oldBase || !newBase || !plan || !chat) {
  console.error('需要 --old、--new、--plan、--chat')
  process.exit(2)
}

const PAGES = [
  ['today', '#today'],
  ['account', '#account'],
  ['market', '#market'],
  ['plans', '#plans'],
  [`plans-${plan}`, `#plans/${plan}`],
  ['watch', '#watch'],
  ['watch-MSFT', '#watch/MSFT'],
  ['retrospect', '#retrospect'],
  ['backtest', '#backtest'],
  ['jobs', '#jobs'],
  ['chat', `#chat/${chat}`],
  ['settings', '#today'],
  ['pane-dash', '#today', 'dash'],
  ['pane-market', '#today', 'market'],
  ['pane-jobs', '#today', 'jobs'],
  ['pane-tools', '#today', 'tools'],
]

// 两套页面的中栏用同一组类名
const CENTER = '.min-w-0.flex-1.overflow-y-auto.bg-card'

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

async function startChrome() {
  const profile = join(out, 'chrome-profile')
  rmSync(profile, { recursive: true, force: true })
  const child = spawn(chrome, ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--disable-gpu', '--window-size=1440,2400', 'about:blank'], { stdio: 'ignore' })
  for (let i = 0; i < 100; i += 1) {
    try {
      const port = readFileSync(join(profile, 'DevToolsActivePort'), 'utf-8').split('\n')[0]
      if (port) return { child, port }
    } catch {
      // not written yet
    }
    await sleep(100)
  }
  child.kill()
  throw new Error('Chrome 没有起来')
}

async function openPage(port, url, pane) {
  const target = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json()
  const socket = new WebSocket(target.webSocketDebuggerUrl)
  await new Promise((ok, fail) => {
    socket.onopen = ok
    socket.onerror = fail
  })
  let next = 0
  const waiting = new Map()
  socket.onmessage = (event) => {
    const message = JSON.parse(event.data)
    waiting.get(message.id)?.(message)
    waiting.delete(message.id)
  }
  const send = (method, params = {}) =>
    new Promise((ok) => {
      next += 1
      waiting.set(next, ok)
      socket.send(JSON.stringify({ id: next, method, params }))
    })
  const evaluate = async (expression) => (await send('Runtime.evaluate', { expression, returnByValue: true })).result?.result?.value
  await send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 2400, deviceScaleFactor: 1, mobile: false })
  // 两套页面用同一个键记住打开的是哪个右侧面板
  await send('Page.enable')
  await send('Page.addScriptToEvaluateOnNewDocument', { source: `localStorage.setItem('ws.drawer', ${JSON.stringify(pane)})` })
  await send('Page.navigate', { url })
  return {
    evaluate,
    close: async () => {
      socket.close()
      await fetch(`http://127.0.0.1:${port}/json/close/${target.id}`)
    },
  }
}

/** Waits until the text of `selector` stops changing (and no skeleton is left). */
async function settledText(page, selector) {
  let last = ''
  let still = 0
  for (let i = 0; i < 100; i += 1) {
    await sleep(200)
    const [text, loading] = (await page.evaluate(
      `[document.querySelector(${JSON.stringify(selector)})?.innerText ?? '', document.querySelectorAll('[data-slot="skeleton"]').length]`,
    )) ?? ['', 1]
    still = text && text === last && !loading ? still + 1 : 0
    last = text
    if (still >= 6) break
  }
  return last
}

async function textOf(port, base, name, hash, pane) {
  const page = await openPage(port, `${base}/${hash}`, pane ?? 'dash')
  try {
    if (pane) return await settledText(page, 'aside[aria-label="侧览"]')
    const center = await settledText(page, CENTER)
    if (name !== 'settings') {
      const header = (await page.evaluate(`document.querySelector('header')?.innerText ?? ''`)) ?? ''
      return `${header}\n----\n${center}`
    }
    const clicked = await page.evaluate(
      `(() => { const b = [...document.querySelectorAll('button')].find(n => /设置/.test(n.getAttribute('aria-label') ?? '') || n.textContent.trim() === '设置'); b?.click(); return Boolean(b) })()`,
    )
    if (!clicked) return '（找不到设置按钮）'
    return await settledText(page, '[role="dialog"]')
  } finally {
    await page.close()
  }
}

const PATTERNS = [
  ['数字', /[-+−]?\$?\d+(?:,\d{3})*(?:\.\d+)?%?/g],
  ['中文', /[㐀-鿿]+/g],
  ['代码', /[A-Za-z][A-Za-z0-9_.-]*/g],
]

function difference(left, right, pattern) {
  const count = new Map()
  for (const token of left.match(pattern) ?? []) count.set(token, (count.get(token) ?? 0) + 1)
  for (const token of right.match(pattern) ?? []) count.set(token, (count.get(token) ?? 0) - 1)
  const only = (sign) =>
    [...count]
      .filter(([, n]) => n * sign > 0)
      .map(([token, n]) => (Math.abs(n) > 1 ? `${token}×${Math.abs(n)}` : token))
      .sort()
  return { onlyOld: only(1), onlyNew: only(-1) }
}

mkdirSync(out, { recursive: true })
const { child, port } = await startChrome()
let differing = 0
const report = []
try {
  for (const [name, hash, pane] of PAGES) {
    const before = await textOf(port, oldBase, name, hash, pane)
    const after = await textOf(port, newBase, name, hash, pane)
    writeFileSync(join(out, `${name}.old.txt`), before)
    writeFileSync(join(out, `${name}.new.txt`), after)
    const lines = []
    for (const [label, pattern] of PATTERNS) {
      const { onlyOld, onlyNew } = difference(before, after, pattern)
      if (onlyOld.length) lines.push(`  - ${label}，只在旧页面：${onlyOld.join('、')}`)
      if (onlyNew.length) lines.push(`  - ${label}，只在新页面：${onlyNew.join('、')}`)
    }
    if (!before || !after) lines.push('  - 有一侧没有取到内容')
    if (lines.length) differing += 1
    report.push(`- ${name}（${before.length} / ${after.length} 字符）：${lines.length ? '有差异' : '一致'}`, ...lines)
  }
} finally {
  child.kill()
}
console.log(report.join('\n'))
console.log(`\n${PAGES.length} 页，${differing} 页有差异；逐页文本在 ${out}`)
process.exit(differing ? 1 : 0)
