import { describe, expect, it } from 'vitest'

import { timelineRows } from './requestTimeline'

const labels = {
  APPLYING: '执行 Apply',
  FAILED_RETRYABLE: '失败(可重试)',
  PENDING_APPROVAL: '待审批',
}

// The detail timeline used to reduce every status change to its transition
// text. The backend attaches the failure cause to that same event, so a
// failed request showed "执行 Apply → 失败(可重试)" and nothing about why.
describe('timelineRows', () => {
  it('keeps the message of an event that also changes status', () => {
    const rows = timelineRows(
      [
        {
          fromStatus: 'REQUEST_STATUS_PENDING_APPROVAL',
          toStatus: 'REQUEST_STATUS_APPLYING',
          message: '',
          occurredAt: '2026-12-19T05:27:40+08:00',
        },
        {
          fromStatus: 'REQUEST_STATUS_APPLYING',
          toStatus: 'REQUEST_STATUS_FAILED_RETRYABLE',
          message: 'run apply: MissingParameter: ZoneId is not supplied',
          occurredAt: '2026-12-19T05:27:42+08:00',
        },
      ],
      labels,
    )

    expect(rows).toHaveLength(2)
    expect(rows[0]).toMatchObject({ transition: '待审批 → 执行 Apply', detail: '' })
    expect(rows[1]).toMatchObject({
      transition: '执行 Apply → 失败(可重试)',
      detail: 'run apply: MissingParameter: ZoneId is not supplied',
      color: 'red',
    })
  })

  it('orders events oldest first', () => {
    const rows = timelineRows(
      [
        { toStatus: 'REQUEST_STATUS_FAILED_RETRYABLE', occurredAt: '2026-12-19T05:27:42+08:00', message: 'late' },
        { toStatus: 'REQUEST_STATUS_APPLYING', occurredAt: '2026-12-19T05:27:40+08:00' },
      ],
      labels,
    )
    expect(rows.map((r) => r.transition)).toEqual(['执行 Apply', '失败(可重试)'])
  })

  it('collapses a repeated transition but keeps the message of either copy', () => {
    const rows = timelineRows(
      [
        { fromStatus: 'REQUEST_STATUS_APPLYING', toStatus: 'REQUEST_STATUS_FAILED_RETRYABLE', message: '', occurredAt: '2026-12-19T05:27:42+08:00' },
        { fromStatus: 'REQUEST_STATUS_APPLYING', toStatus: 'REQUEST_STATUS_FAILED_RETRYABLE', message: 'the cause', occurredAt: '2026-12-19T05:27:42+08:00' },
      ],
      labels,
    )
    expect(rows).toHaveLength(1)
    expect(rows[0].detail).toBe('the cause')
  })

  it('uses the message as the row text when the event has no transition', () => {
    const rows = timelineRows([{ message: 'plan started', occurredAt: '2026-12-19T05:27:00+08:00' }], labels)
    expect(rows[0].transition).toBe('')
    expect(rows[0].detail).toBe('plan started')
  })

  it('strips terminal colour codes from the message', () => {
    const rows = timelineRows(
      [{ message: 'Error: \u001b[31m[ERROR]\u001b[0m provider failed', occurredAt: '2026-12-19T05:27:00+08:00' }],
      labels,
    )
    expect(rows[0].detail).toBe('Error: [ERROR] provider failed')
  })
})
