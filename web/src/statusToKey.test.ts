import { describe, expect, it } from 'vitest'

import { RequestStatus as ProtoRequestStatus } from './gen/platform/v1/common/enum_pb.js'
import { statusToKey } from './api'

// name, numeric enum value, expected UI key. Every row asserts that the
// NUMERIC enum, the Connect-JSON STRING name, and the stringified number all
// resolve to the SAME key — the old code kept two hand-written branches that
// disagreed (numeric FAILED_TERMINAL → 'failed' vs string → 'failed_terminal',
// numeric SUCCEEDED → 'completed' vs string → 'succeeded').
const cases: [string, number, string][] = [
  ['REQUEST_STATUS_SUBMITTED', ProtoRequestStatus.SUBMITTED, 'submitted'],
  ['REQUEST_STATUS_GENERATING', ProtoRequestStatus.GENERATING, 'generating'],
  ['REQUEST_STATUS_PENDING_ADMISSION', ProtoRequestStatus.PENDING_ADMISSION, 'draft'],
  ['REQUEST_STATUS_PLANNING', ProtoRequestStatus.PLANNING, 'planning'],
  ['REQUEST_STATUS_PLAN_READY', ProtoRequestStatus.PLAN_READY, 'plan_ready'],
  ['REQUEST_STATUS_PENDING_APPROVAL', ProtoRequestStatus.PENDING_APPROVAL, 'pending_approval'],
  ['REQUEST_STATUS_APPLYING', ProtoRequestStatus.APPLYING, 'applying'],
  ['REQUEST_STATUS_RECONCILING', ProtoRequestStatus.RECONCILING, 'reconciling'],
  ['REQUEST_STATUS_SUCCEEDED', ProtoRequestStatus.SUCCEEDED, 'succeeded'],
  ['REQUEST_STATUS_REJECTED', ProtoRequestStatus.REJECTED, 'rejected'],
  ['REQUEST_STATUS_CANCELLED', ProtoRequestStatus.CANCELLED, 'cancelled'],
  ['REQUEST_STATUS_EXPIRED', ProtoRequestStatus.EXPIRED, 'draft'],
  ['REQUEST_STATUS_FAILED_RETRYABLE', ProtoRequestStatus.FAILED_RETRYABLE, 'failed_retryable'],
  ['REQUEST_STATUS_FAILED_TERMINAL', ProtoRequestStatus.FAILED_TERMINAL, 'failed_terminal'],
  ['REQUEST_STATUS_WAITING_MANUAL', ProtoRequestStatus.WAITING_MANUAL, 'waiting_manual'],
  ['REQUEST_STATUS_RECONCILE_PENDING', ProtoRequestStatus.RECONCILE_PENDING, 'reconciling'],
  ['REQUEST_STATUS_BLOCKED_POLICY', ProtoRequestStatus.BLOCKED_POLICY, 'draft'],
  ['REQUEST_STATUS_BLOCKED_STATE_HEALTH', ProtoRequestStatus.BLOCKED_STATE_HEALTH, 'draft'],
  ['REQUEST_STATUS_PAUSED_DRIFT', ProtoRequestStatus.PAUSED_DRIFT, 'draft'],
  ['REQUEST_STATUS_UNSPECIFIED', ProtoRequestStatus.UNSPECIFIED, 'draft'],
]

describe('statusToKey（数字与字符串输入走同一张映射表）', () => {
  it.each(cases)('%s maps to %s from number AND string name', (name, num, key) => {
    expect(statusToKey(num)).toBe(key)
    expect(statusToKey(name)).toBe(key)
    expect(statusToKey(String(num))).toBe(key)
  })

  it('numeric and string inputs agree for every enum member', () => {
    for (const [name, num] of cases) {
      expect(statusToKey(num), name).toBe(statusToKey(name))
    }
  })

  it('already-mapped UI keys pass through unchanged (fetchRequestDetail remaps)', () => {
    expect(statusToKey('plan_ready')).toBe('plan_ready')
    expect(statusToKey('pending_approval')).toBe('pending_approval')
    expect(statusToKey('failed_terminal')).toBe('failed_terminal')
  })

  it('unknown numeric values fall back to draft', () => {
    expect(statusToKey(999)).toBe('draft')
  })

  it('empty and missing statuses fall back to draft', () => {
    expect(statusToKey('')).toBe('draft')
  })

  it('unknown plain strings surface raw (backend can send new values)', () => {
    expect(statusToKey('some_future_status')).toBe('some_future_status')
  })
})
