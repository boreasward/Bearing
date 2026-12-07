// 回测数字的写法：比例字符串写成百分数，R 与盈亏比原样（接口已定好小数位），空值一律写「—」。
// 「样本不足」不在这里：它由调用方在 stats 整体为 null 时写，不是某个数字缺值。
export const DASH = '—'

/** `0.727` → `72.7%`；null / 空 / 非数字写 —。 */
export function ratioPct(ratio: string | null | undefined): string {
  if (ratio === null || ratio === undefined || ratio === '') return DASH
  const value = Number(ratio) * 100
  return Number.isFinite(value) ? `${value.toFixed(1)}%` : DASH
}

/** 接口给的 R、盈亏比等字符串原样显示；空值写 —。 */
export function plain(value: string | number | null | undefined): string {
  return value === null || value === undefined || value === '' ? DASH : String(value)
}

/** 比对照的差值：正写「高」，负写「低」，零写「持平」。`unit` 是数字后面的字，`fmt` 把绝对值写成文字。 */
export function edgeText(label: string, edge: string | null | undefined, unit: string, fmt: (abs: string) => string): string | null {
  if (edge === null || edge === undefined || edge === '') return null
  const n = Number(edge)
  if (!Number.isFinite(n)) return null
  if (n === 0) return `${label}与对照持平`
  return `${label}比对照${n > 0 ? '高' : '低'} ${fmt(String(Math.abs(n)))}${unit}`
}
