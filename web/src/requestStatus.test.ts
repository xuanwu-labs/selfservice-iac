import { describe, expect, it } from 'vitest'

import { isTerminalStatus } from './requestStatus'

// Terminal keys mirror the backend state machine's terminalStates
// (server/core/orchestrator/state_machine.go): succeeded, rejected,
// cancelled, failed_terminal. The old RequestsPage hardcoded
// ['completed','failed','cancelled','rejected'] — the first two are UI keys
// that statusToKey stopped producing, so succeeded/failed_terminal rows
// wrongly kept a cancel button (the backend then rejected the click).
// Legacy 'completed' / 'failed' stay terminal here defensively: statusToKey
// passes unknown plain strings through, and the RequestStatus union still
// carries them.
describe('isTerminalStatus（取消按钮是否可见的判定）', () => {
  it.each([
    ['succeeded', true],
    ['failed_terminal', true],
    ['cancelled', true],
    ['rejected', true],
    // legacy UI keys (pre-statusToKey union members) stay terminal
    ['completed', true],
    ['failed', true],
  ])('%s is terminal', (key, terminal) => {
    expect(isTerminalStatus(key)).toBe(terminal)
  })

  it.each([
    ['submitted'],
    ['generating'],
    ['planning'],
    ['plan_ready'],
    ['pending_approval'],
    ['applying'],
    ['reconciling'],
    ['failed_retryable'],
    ['waiting_manual'],
    ['draft'],
    ['code_generated'],
  ])('%s is NOT terminal (cancel stays available)', (key) => {
    expect(isTerminalStatus(key)).toBe(false)
  })

  it('unknown keys are not terminal (surface, never hide the button by accident)', () => {
    expect(isTerminalStatus('')).toBe(false)
    expect(isTerminalStatus('some_future_status')).toBe(false)
  })
})
