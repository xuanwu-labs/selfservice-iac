// stackInventory.ts: view model for the resource-inventory detail drawer
// (mvp-close-out 4.7). Pure logic — no React, no RPC — so vitest pins the
// display contract directly (tasks 4.8).
//
// The backend already redacts sensitive output values (D49: value is the
// empty string, only the sensitive flag survives). This model never
// reconstructs secrets; it just decides what the drawer renders, including
// the placeholder labels for empty module / index / uncaptured inventory.

// Display mask for sensitive outputs (spec: "标记为敏感的输出显示为已隐藏").
export const MASKED_OUTPUT = '（已隐藏）'
// Display label for state resources that live in the root module.
export const ROOT_MODULE_LABEL = '根模块'
// Placeholder for an unindexed resource.
export const NO_INDEX_LABEL = '—'

// Input mirrors the inventory fields api.ts attaches to a stack row
// (structural typing keeps tests independent of the RPC client).
export interface StackInventoryInput {
  outputs?: { name: string; value: string; sensitive: boolean }[]
  resources?: {
    type: string
    name: string
    module: string
    index: string
    attributes?: Record<string, string>
  }[]
  lastRequestId?: string
  inventoryCapturedAt?: string
  pinnedCommit?: string
}

export interface StackInventoryOutputRow {
  name: string
  // display-ready value; MASKED_OUTPUT when sensitive
  display: string
  sensitive: boolean
}

export interface StackInventoryResourceRow {
  // stable row key for the antd table (module/type/name/index may repeat
  // across entries, so the combination is what disambiguates)
  key: string
  type: string
  name: string
  // '根模块' for root-module resources (backend sends empty module)
  module: string
  // '—' for unindexed resources (backend sends empty index)
  index: string
  attributes: { key: string; value: string }[]
}

export interface StackInventoryDetail {
  // true when the stack has an inventory_captured_at — everything else may
  // still carry data, but the drawer renders 暂无 sections until this is set
  captured: boolean
  outputs: StackInventoryOutputRow[]
  resources: StackInventoryResourceRow[]
  // last request snowflake (decimal string) for the drawer's ticket link;
  // '' = unknown
  lastRequestId: string
  // last commit touching the stack (drawer's 代码 commit section); '' = none
  commit: string
}

// stackInventoryDetail projects a stack row into what the detail drawer
// displays: output values (sensitive masked), resource rows with display
// placeholders, and the link identities.
export function stackInventoryDetail(stack: StackInventoryInput | null | undefined): StackInventoryDetail {
  const outputs: StackInventoryOutputRow[] = (stack?.outputs ?? []).map((o) => ({
    name: o.name,
    display: o.sensitive ? MASKED_OUTPUT : o.value,
    sensitive: o.sensitive,
  }))

  const resources: StackInventoryResourceRow[] = (stack?.resources ?? []).map((r) => ({
    key: [r.module, r.type, r.name, r.index].join('/'),
    type: r.type,
    name: r.name,
    module: r.module === '' ? ROOT_MODULE_LABEL : r.module,
    index: r.index === '' ? NO_INDEX_LABEL : r.index,
    attributes: Object.entries(r.attributes ?? {}).map(([key, value]) => ({ key, value })),
  }))

  return {
    captured: (stack?.inventoryCapturedAt ?? '') !== '',
    outputs,
    resources,
    lastRequestId: stack?.lastRequestId ?? '',
    commit: stack?.pinnedCommit ?? '',
  }
}
