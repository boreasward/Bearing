import { afterEach, describe, expect, it } from 'vitest'
import { TOOL_NAMES } from './registry'
import { toolsByGroup, toolSummary, toolLabel } from './tool-catalog'
import { setMarket } from '$lib/markets.svelte'
import { isMutatingTool } from './tool-write'

describe('tool catalog', () => {
  it('covers every tool exactly once in five groups', () => {
    const groups = toolsByGroup()
    expect(groups.map(group => group.tools.length)).toEqual([15, 13, 3, 4, 3])
    const names = groups.flatMap(group => group.tools.map(tool => tool.name))
    expect(new Set(names).size).toBe(names.length)
    expect([...names].sort()).toEqual([...TOOL_NAMES].sort())
  })

  it('write kinds agree with the mutating tool set', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    expect(new Set(tools.filter(tool => tool.write !== 'none').map(tool => tool.name))).toEqual(new Set(TOOL_NAMES.filter(isMutatingTool)))
    expect(tools.filter(tool => tool.write === 'confirm')).toHaveLength(14)
  })

  it('v3.3 rotation tools: the table is read only, saving and withdrawing confirm first', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    const byName = Object.fromEntries(tools.map(tool => [tool.name, tool]))
    expect(byName.get_rotation_table.write).toBe('none')
    expect(byName.save_rotation.write).toBe('confirm')
    expect(byName.withdraw_rotation.write).toBe('confirm')
    expect(byName.get_rotation_table.label).toBe('换仓比较表')
    expect(byName.save_rotation.label).toBe('保存换仓结论')
    expect(byName.withdraw_rotation.label).toBe('撤回换仓指令')
    expect(toolsByGroup().find(group => group.key === 'plan')!.tools.map(tool => tool.name)).toEqual(expect.arrayContaining(['get_rotation_table', 'save_rotation', 'withdraw_rotation']))
    expect(isMutatingTool('save_rotation')).toBe(true)
    expect(isMutatingTool('withdraw_rotation')).toBe(true)
    expect(isMutatingTool('get_rotation_table')).toBe(false)
  })

  it('summaries are user-facing', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    for (const tool of tools) {
      expect(tool.summary).toMatch(/。$/)
      expect(tool.summary).not.toMatch(/request_id|confirmed|幂等|宿主/)
    }
  })
})

describe('A 股用词与四条专有说明', () => {
  afterEach(() => setMarket('us'))
  it('美股的说明与名称不变', () => {
    expect(toolSummary('confirm_stop_order', 'SPY')).toBe('确认你已在券商挂好止损单。')
    expect(toolSummary('get_market', 'SPY')).toBe('当天的市场环境：区制、广度、SPY 20 日收益、板块 ETF 强弱与宏观指标。')
    expect(toolSummary('get_filings', 'SPY')).toBe('某只股票最近的 SEC 申报，最多 20 条。')
    expect(toolLabel('confirm_stop_order')).toBe('确认止损单')
  })
  it('A 股下「止损单」换成「条件单」', () => {
    setMarket('cn')
    expect(toolSummary('confirm_stop_order', '沪深 300')).toBe('确认你已在券商挂好条件单。')
    expect(toolSummary('record_trade', '沪深 300')).toBe('记一笔成交；买入会关联计划并给出条件单指令，卖完给出平仓结果。')
    expect(toolLabel('confirm_stop_order')).toBe('确认条件单')
    expect(toolsByGroup('沪深 300').flatMap(group => group.tools).find(tool => tool.name === 'confirm_stop_order')!.label).toBe('确认条件单')
  })
  it('A 股下 get_market / get_filings / get_fundamentals / ensure_data 用与后端 CN_DESCRIPTIONS 相同的句子', () => {
    setMarket('cn')
    expect(toolSummary('get_market', '沪深 300')).toBe('读取当日市场环境：区制标签与档位、广度、沪深 300 20 日收益、行业 ETF 强弱表与宏观指标（宏观只有国债期限利差，没有信用利差）；每天看盘先调它。')
    expect(toolSummary('get_filings', '沪深 300')).toBe('读取某只股票最近 days 天的公告列表（日期、标题、类别、PDF 链接；只有标题，没有正文），最多 20 条。')
    expect(toolSummary('get_fundamentals', '沪深 300')).toBe('读取某只股票最近几个财季的三大报表科目（每条指标一行，最新在前；利润表与现金流量表是单季值，数据源没有的科目给空值并写明），最多 40 行。')
    expect(toolSummary('ensure_data', '沪深 300')).toBe('给名单外的股票补日线、资讯、公告、财报日与基本面五族数据（仅对话模式），返回各族覆盖率。')
    expect(toolSummary('get_news', '沪深 300')).toBe('某只股票最近几天的新闻，最多 20 条。')
  })
})
