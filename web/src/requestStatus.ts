// requestStatus.ts: pure helpers over the human-facing RequestStatus keys
// (the keys statusToKey in api.ts produces). Kept free of React / RPC
// imports so vitest can pin the behavior directly.
//
// The single consumer rule (mvp-close-out 4.8 + RequestsPage defect): the
// cancel button is shown only for non-terminal requests, and "terminal"
// must match the backend state machine, not a stale hand-written list.

// terminalStatusKeys mirrors terminalStates in
// server/core/orchestrator/state_machine.go — the statuses with no outgoing
// transitions (cancel is rejected there): succeeded, rejected, cancelled,
// failed_terminal. The legacy UI keys 'completed' / 'failed' (pre-statusToKey
// union members that statusToKey no longer produces but still passes through)
// remain terminal defensively so an old cached key can never resurface a
// cancel button on a finished request.
const terminalStatusKeys: ReadonlySet<string> = new Set([
  'succeeded',
  'failed_terminal',
  'cancelled',
  'rejected',
  // legacy aliases of succeeded / failed_terminal (kept terminal)
  'completed',
  'failed',
])

// isTerminalStatus reports whether a RequestStatus key (the statusToKey
// output) has no legal outgoing transition, i.e. cancel no longer applies.
export function isTerminalStatus(key: string): boolean {
  return terminalStatusKeys.has(key)
}
