import type { ReactNode } from 'react'
import { Label } from '@/components/ui/label'

type Control = { id: string; describedby: string | undefined; invalid: boolean }

type Props = {
  label: string
  id: string
  hint?: string
  error?: string | null
  required?: boolean
  children: (control: Control) => ReactNode
}

/** Label above, hint and error below, both tied to the control. */
export function Field({ label, id, hint, error = null, required = false, children }: Props) {
  const hintId = `${id}-hint`
  const errorId = `${id}-error`
  const describedby = [hint ? hintId : null, error ? errorId : null].filter(Boolean).join(' ') || undefined
  return (
    <div className="grid gap-1.5" data-slot="field">
      <div className="flex items-center gap-1">
        <Label htmlFor={id}>{label}</Label>
        {required && (
          <span aria-hidden className="text-sm leading-none text-destructive">
            *
          </span>
        )}
      </div>
      {children({ id, describedby, invalid: Boolean(error) })}
      {hint && (
        <p id={hintId} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
      {error && (
        <p id={errorId} role="alert" className="text-xs text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}
