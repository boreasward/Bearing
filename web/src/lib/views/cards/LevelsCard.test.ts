import { afterEach, expect, it } from 'vitest'
import { cleanup, render } from '@testing-library/svelte'
import LevelsCard from './LevelsCard.svelte'
import { fixture, meta } from '../test-fixtures'
afterEach(cleanup)
it('renders compute_plan_levels with provenance', () => {
 const { container } = render(LevelsCard, { data: fixture('compute_plan_levels'), meta })
 expect(container).toHaveTextContent('ATR'); expect(container).toHaveTextContent('call:7')
})
it('explains missing values', () => {
 const { container } = render(LevelsCard, { data: {}, meta })
 expect(container).toHaveTextContent('没算')
})
it('shows the three targets with their sources, the signal and the short-of-room note', () => {
 const base = fixture('compute_plan_levels') as Record<string, unknown>
 const { container } = render(LevelsCard, { data: { ...base, short: true, short_amount: '120.50' }, meta })
 expect(container).toHaveTextContent('第一目标位 $155.50 波段高点')
 expect(container).toHaveTextContent('第三目标位 $164.27 风险的 3 倍')
 expect(container).toHaveTextContent('信号：回调结束')
 expect(container).toHaveTextContent('钱不够，差 $120.50')
})
