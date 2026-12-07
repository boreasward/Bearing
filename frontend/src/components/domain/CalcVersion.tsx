/** `口径 review-8`: the calculation version in code style. */
export function CalcVersion({ version }: { version: string }) {
  return (
    <span className="text-xs text-muted-foreground">
      口径 <code className="rounded-sm bg-muted px-0.5 font-mono">{version}</code>
    </span>
  )
}
