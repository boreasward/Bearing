import type { Tone } from './status'

// The look of each tone (pill box + dot), shared by StatusPill (key from the status table) and TonePill (words
// that come from the API, tone picked by the caller). The label stays in text-foreground: tinted text on a tinted
// pill is under 4.5:1 in the light theme, so the tone is carried by the dot, the border and the tint.
export const PILL: Record<Tone, { box: string; dot: string }> = {
  success: { box: 'border-success/40 bg-success/10', dot: 'bg-success' },
  warn: { box: 'border-warn/40 bg-warn/10', dot: 'bg-warn' },
  danger: { box: 'border-destructive/40 bg-destructive/10', dot: 'bg-destructive' },
  info: { box: 'border-info/40 bg-info/10', dot: 'bg-info' },
  running: { box: 'border-running/40 bg-running/10', dot: 'bg-running' },
  neutral: { box: 'border-neutral/40 bg-neutral/10', dot: 'bg-neutral' },
}
