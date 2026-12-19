// enums.ts: ONE place converting numeric proto enums to the string keys the
// pages render + the Chinese labels users read (W13 F2/F5).
//
// Regression being fixed: pages keyed on string names ('deprecated') while
// api.ts stored `status.toString()` ("3") — tags rendered blank and
// deprecated items stayed requestable because no comparison ever matched.
import {
  ApprovalRunStatus,
  CatalogItemStatus,
  ModuleStatus,
  StackMigrationStatus,
} from './gen/platform/v1/common/enum_pb'

type ProtoEnum = Record<string, number>

// The generated TS enums use SHORT value names (DRAFT = 1, not
// CATALOG_ITEM_STATUS_DRAFT); reverse-lookup gives the short key.
function toKey(proto: ProtoEnum, value: number | string | undefined, fallback: string): string {
  const num = typeof value === 'number' ? value : Number(value)
  if (!Number.isNaN(num) && num !== 0) {
    for (const [name, n] of Object.entries(proto)) {
      if (n === num) return name
    }
  }
  return fallback
}

export function catalogStatusToKey(v: number | string | undefined): string {
  return toKey(CatalogItemStatus as unknown as ProtoEnum, v, 'UNKNOWN')
}

export const catalogStatusLabels: Record<string, string> = {
  DRAFT: '草稿',
  ACTIVE: '已发布',
  DEPRECATED: '已废弃',
  ARCHIVED: '已归档',
  BLOCKED: '已封禁',
  UNKNOWN: '未知',
}

export function moduleStatusToKey(v: number | string | undefined): string {
  return toKey(ModuleStatus as unknown as ProtoEnum, v, 'UNKNOWN')
}

export const moduleStatusLabels: Record<string, string> = {
  PENDING_VALIDATION: '待校验',
  VALIDATED: '已校验',
  VALIDATION_FAILED: '校验失败',
  DEPRECATED: '已废弃',
  UNKNOWN: '未知',
}

export function approvalRunStatusToKey(v: number | string | undefined): string {
  return toKey(ApprovalRunStatus as unknown as ProtoEnum, v, 'UNKNOWN')
}

export const approvalRunStatusLabels: Record<string, string> = {
  PENDING: '待审批',
  APPROVED: '已批准',
  REJECTED: '已拒绝',
  EXPIRED: '已过期',
  UNKNOWN: '未知',
}

export function migrationStatusToKey(v: number | string | undefined): string {
  return toKey(StackMigrationStatus as unknown as ProtoEnum, v, 'UNKNOWN')
}

export const migrationStatusLabels: Record<string, string> = {
  STABLE: '稳定',
  MIGRATION_PENDING: '待迁移',
  MIGRATING: '迁移中',
  DEPRECATED: '已废弃',
  UNKNOWN: '未知',
}

/**
 * What the stack tables render for a Stack's migration status. api.ts hands
 * the page the short key ("STABLE"), so it must be labelled directly:
 * migrationStatusToKey only reads numbers, and converting the key a second
 * time turned every deployed stack into 未知.
 */
export function migrationStatusTag(status: string): { key: string; label: string; color: string } {
  const key = migrationStatusLabels[status] ? status : 'UNKNOWN'
  const color = key === 'STABLE' ? 'success' : key === 'DEPRECATED' ? 'error' : 'warning'
  return { key, label: migrationStatusLabels[key], color }
}

/** Items that must not be requestable anymore. */
export const nonRequestableCatalogStatuses = new Set(['DEPRECATED', 'ARCHIVED', 'BLOCKED'])
