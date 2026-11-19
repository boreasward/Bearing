import { afterEach, expect, it } from 'vitest'
import { cleanup, render, screen } from '@testing-library/svelte'
import AgendaCard from './AgendaCard.svelte'
import { fixture, meta } from '../test-fixtures'
afterEach(cleanup)
it('uses agenda groups and explains empty groups', () => {
 render(AgendaCard, { data: { ...(fixture('get_agenda') as object), signals: [] }, meta })
 for (const title of ['持仓复查','信号确认']) expect(screen.getByRole('heading', { name: title })).toBeInTheDocument()
 expect(screen.getByText('无')).toBeInTheDocument()
})
it('lists the holdings and the signals waiting for confirmation', () => {
 const { container } = render(AgendaCard, { data: fixture('get_agenda'), meta })
 expect(container).toHaveTextContent('AAPL · 待处理')
 expect(container).toHaveTextContent('MSFT · 待处理')
 expect(container).toHaveTextContent('一句话总结：还没写')
})
