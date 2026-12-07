type Props = {
  version: number | string
  latest?: number | null
  href?: string
  latestHref?: string
  /** `concept:<id>@<v>` / `know:<id>@<v>`: the native tooltip, kept as data-ref. */
  reference?: string
}

/** `第 k 版`; the newest says 「最新」, an older one links to the newest. A text version is shown as it is. */
export function VersionChip({ version, latest = null, href, latestHref, reference }: Props) {
  const label = typeof version === 'number' ? `第 ${version} 版` : version
  const isOlder = typeof version === 'number' && latest !== null && latest > version
  return (
    <span className="inline-flex items-baseline gap-1.5" title={reference} data-ref={reference}>
      {href ? (
        <a href={href} className="text-primary underline underline-offset-2">
          {label}
        </a>
      ) : (
        <span>{label}</span>
      )}
      {latest !== null && latest === version && <span className="text-xs text-muted-foreground">最新</span>}
      {isOlder &&
        (latestHref ? (
          <a href={latestHref} className="text-xs text-primary underline underline-offset-2">
            最新第 {latest} 版
          </a>
        ) : (
          <span className="text-xs text-muted-foreground">最新第 {latest} 版</span>
        ))}
    </span>
  )
}
