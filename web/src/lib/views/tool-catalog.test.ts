import { describe, expect, it } from 'vitest'
import { TOOL_NAMES } from './registry'
import { toolsByGroup } from './tool-catalog'
import { isMutatingTool } from './tool-write'

describe('tool catalog', () => {
  it('covers every tool exactly once in four groups (31 tools)', () => {
    const groups = toolsByGroup()
    expect(groups.map(group => group.key)).toEqual(['read', 'plan', 'ledger', 'watch'])
    expect(groups.map(group => group.tools.length)).toEqual([16, 8, 4, 3])
    expect(TOOL_NAMES).toHaveLength(31)
    const names = groups.flatMap(group => group.tools.map(tool => tool.name))
    expect(new Set(names).size).toBe(names.length)
    expect([...names].sort()).toEqual([...TOOL_NAMES].sort())
  })

  it('write kinds agree with the mutating tool set', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    expect(new Set(tools.filter(tool => tool.write !== 'none').map(tool => tool.name))).toEqual(new Set(TOOL_NAMES.filter(isMutatingTool)))
    expect(tools.filter(tool => tool.write === 'confirm')).toHaveLength(9)
  })

  it('v3.5 watchlist tools: the reads are read only, the name list writes after confirming', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    const byName = Object.fromEntries(tools.map(tool => [tool.name, tool]))
    for (const name of ['get_watchlist', 'get_checkup', 'get_signal_stats']) {
      expect(byName[name].write).toBe('none')
      expect(isMutatingTool(name)).toBe(false)
    }
    expect(byName.get_checkup.label).toBe('单只体检')
    expect(byName.watchlist_add.write).toBe('confirm')
    expect(byName.save_plan.write).toBe('direct')
  })

  it('no research, rotation or candidate tool is left', () => {
    const names = toolsByGroup().flatMap(group => group.tools.map(tool => tool.name))
    expect(names.filter(name => /research|rotation|candidates|continue_plan|revise_plan/.test(name))).toEqual([])
  })

  it('summaries are user-facing', () => {
    const tools = toolsByGroup().flatMap(group => group.tools)
    for (const tool of tools) {
      expect(tool.summary).toMatch(/。$/)
      expect(tool.summary).not.toMatch(/request_id|confirmed|幂等|宿主/)
    }
  })
})
