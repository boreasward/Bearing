// The two controls the forms are made of, each inside the labelled Field.
import { Field } from '@/components/domain/Field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'

type Common = { label: string; id: string; hint?: string; required?: boolean; value: string; onChange: (value: string) => void }

export function TextField({ label, id, hint, required, value, onChange, type, numeric }: Common & { type?: 'date' | 'time'; numeric?: boolean }) {
  return (
    <Field label={label} id={id} hint={hint} required={required}>
      {(field) => (
        <Input
          id={field.id}
          aria-describedby={field.describedby}
          type={type}
          step={type === 'time' ? 60 : undefined}
          inputMode={numeric ? 'decimal' : undefined}
          className={numeric ? 'text-right tabular-nums' : undefined}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
      )}
    </Field>
  )
}

export function ChoiceField({ label, id, hint, required, value, onChange, options }: Common & { options: Record<string, string> }) {
  return (
    <Field label={label} id={id} hint={hint} required={required}>
      {(field) => (
        <Select value={value} onValueChange={onChange}>
          <SelectTrigger id={field.id} aria-describedby={field.describedby} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {Object.entries(options).map(([key, text]) => (
              <SelectItem key={key} value={key}>
                {text}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      )}
    </Field>
  )
}
