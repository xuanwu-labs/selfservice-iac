// requestTabs.ts: the tab bar of the request list. The fourth tab holds every
// request that is no longer pending or in progress — succeeded, failed,
// rejected and cancelled — so its label says "finished" rather than
// "completed".
export type RequestTabKey = 'all' | 'pending' | 'in_progress' | 'done'

export interface RequestTabCounts {
  all: number
  pending: number
  in_progress: number
  done: number
}

export function requestTabs(counts: RequestTabCounts): { key: RequestTabKey; label: string }[] {
  return [
    { key: 'all', label: `全部 (${counts.all})` },
    { key: 'pending', label: `待审批 (${counts.pending})` },
    { key: 'in_progress', label: `进行中 (${counts.in_progress})` },
    { key: 'done', label: `已结束 (${counts.done})` },
  ]
}
