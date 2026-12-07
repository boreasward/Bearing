import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { parseMarkdown, type Run } from '@/lib/markdown'

const runs = (list: Run[]) => list.map((run, i) => (run.bold ? <strong key={i}>{run.text}</strong> : <span key={i}>{run.text}</span>))

/** Renders the brief's markdown as elements, never as HTML text. `#` becomes h2: it sits under the page header. */
export function Markdown({ source }: { source: string }) {
  return (
    <div className="grid gap-2 text-sm">
      {parseMarkdown(source).map((block, i) => {
        if (block.type === 'heading') {
          const Heading = `h${Math.min(block.level + 1, 4)}` as 'h2' | 'h3' | 'h4'
          return (
            <Heading key={i} className="text-base font-medium">
              {runs(block.runs)}
            </Heading>
          )
        }
        if (block.type === 'paragraph') {
          return (
            <p key={i} className="whitespace-pre-line">
              {runs(block.runs)}
            </p>
          )
        }
        if (block.type === 'list') {
          return (
            <ul key={i} className="grid list-disc gap-1 pl-5">
              {block.items.map((item, j) => (
                <li key={j}>{runs(item)}</li>
              ))}
            </ul>
          )
        }
        return (
          <Table key={i}>
            <TableHeader>
              <TableRow>
                {block.header.map((cell, j) => (
                  <TableHead key={j}>{cell}</TableHead>
                ))}
              </TableRow>
            </TableHeader>
            <TableBody>
              {block.rows.map((row, j) => (
                <TableRow key={j}>
                  {row.map((cell, k) => (
                    <TableCell key={k}>{cell}</TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )
      })}
    </div>
  )
}
