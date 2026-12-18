// requestTimeline.ts: turns request events into the rows the request detail
// timeline shows. A status change used to be reduced to its transition text
// alone, which dropped the message the backend attaches to the same event —
// a failed request showed "执行 Apply → 失败(可重试)" and nothing about why.

export interface TimelineEventLike {
  fromStatus?: string
  toStatus?: string
  stage?: string
  message?: string
  occurredAt?: string
}

export interface TimelineRow {
  key: string
  color: string
  /** "执行 Apply → 失败(可重试)"; the target status alone when no transition */
  transition: string
  /** The event message (a failure cause), '' when the event carries none */
  detail: string
  time: string
}

const terminalColour = /\u001b\[[0-9;]*m/g

// statusKey accepts the short key the API layer produces and the full proto
// name, so the function can be fed either.
function statusKey(status: string | undefined): string {
  return status ? String(status).replace('REQUEST_STATUS_', '').toUpperCase() : ''
}

export function timelineRows(events: TimelineEventLike[], labels: Record<string, string> = {}): TimelineRow[] {
  const sorted = [...events].sort((a, b) => ((a.occurredAt ?? '') < (b.occurredAt ?? '') ? -1 : 1))
  const rows = new Map<string, TimelineRow>()
  for (const ev of sorted) {
    const fromKey = statusKey(ev.fromStatus)
    const toKey = statusKey(ev.toStatus)
    const from = fromKey ? (labels[fromKey] ?? fromKey) : ''
    const to = toKey ? (labels[toKey] ?? toKey) : ''
    const key = `${ev.fromStatus ?? ''}|${ev.toStatus ?? ''}|${ev.stage ?? ''}`
    const detail = (ev.message ?? '').replace(terminalColour, '').trim()
    // Repeated transitions collapse into one row; the copy that carries the
    // message lends it to that row.
    const existing = rows.get(key)
    if (existing) {
      if (!existing.detail && detail) existing.detail = detail
      continue
    }
    rows.set(key, {
      key,
      color: toKey === 'SUCCEEDED' ? 'green' : toKey.includes('FAILED') ? 'red' : 'blue',
      transition: from && to && from !== to ? `${from} → ${to}` : to,
      detail,
      time: ev.occurredAt ? new Date(ev.occurredAt).toLocaleString() : '',
    })
  }
  return [...rows.values()]
}
