import { Button } from '@/components/ui/button'

type Props = {
  reference: string
  onFact?: (key: string) => void
  onCall?: (reference: string) => void
  expanded?: boolean
}

/** One reference: fact: and call: are link-style buttons when the caller can act on them, anything else is text. */
export function RefLink({ reference, onFact, onCall, expanded = false }: Props) {
  const link = 'select-text text-[length:inherit] font-normal'
  if (reference.startsWith('fact:') && onFact) {
    return (
      <Button variant="link" size="sm" className={link} onClick={() => onFact(reference.slice('fact:'.length))}>
        {reference}
      </Button>
    )
  }
  if (reference.startsWith('call:') && onCall) {
    return (
      <Button variant="link" size="sm" className={link} aria-expanded={expanded} onClick={() => onCall(reference)}>
        {reference}
      </Button>
    )
  }
  return <span>{reference}</span>
}
