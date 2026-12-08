// 「带进对话」 of a page: this row or card becomes the subject of the next question.
import { Button } from '@/components/ui/button'
import { bringToChat } from './actions'

export function BringButton({ ticker, planId = null }: { ticker: string; planId?: number | null }) {
  return (
    <Button size="sm" variant="ghost" onClick={() => bringToChat({ ticker, id: planId })}>
      带进对话
    </Button>
  )
}
