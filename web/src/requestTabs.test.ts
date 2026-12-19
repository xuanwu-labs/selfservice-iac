import { describe, expect, it } from 'vitest'

import { requestTabs } from './requestTabs'

// The fourth tab of the request list counts every terminal status: succeeded,
// failed, rejected and cancelled. It used to be labelled 已完成, which read as
// "all of these succeeded" — after cancelling one request it showed 已完成 (50)
// for a list without a single successful request.
describe('requestTabs', () => {
  it('names the terminal-status tab by what it holds', () => {
    const tabs = requestTabs({ all: 50, pending: 0, in_progress: 0, done: 50 })
    const done = tabs.find((t) => t.key === 'done')
    expect(done?.label).toBe('已结束 (50)')
  })

  it('shows the count of each bucket in its label', () => {
    const tabs = requestTabs({ all: 9, pending: 3, in_progress: 2, done: 4 })
    expect(tabs.map((t) => t.key)).toEqual(['all', 'pending', 'in_progress', 'done'])
    expect(tabs.map((t) => t.label)).toEqual(['全部 (9)', '待审批 (3)', '进行中 (2)', '已结束 (4)'])
  })
})
