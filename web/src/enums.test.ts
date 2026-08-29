import { describe, expect, it } from 'vitest'

import {
  approvalRunStatusLabels,
  approvalRunStatusToKey,
  catalogStatusLabels,
  catalogStatusToKey,
  migrationStatusLabels,
  migrationStatusToKey,
  moduleStatusLabels,
  moduleStatusToKey,
  nonRequestableCatalogStatuses,
} from './enums'

describe('catalog status (proto enum → key → label)', () => {
  it('maps numeric enums to string keys', () => {
    expect(catalogStatusToKey(1)).toBe('DRAFT')
    expect(catalogStatusToKey(2)).toBe('ACTIVE')
    expect(catalogStatusToKey(3)).toBe('DEPRECATED')
    expect(catalogStatusToKey('3')).toBe('DEPRECATED')
  })

  it('every mapped key has a Chinese label (no blank tags)', () => {
    for (const key of [
      'DRAFT',
      'ACTIVE',
      'DEPRECATED',
      'ARCHIVED',
      'BLOCKED',
    ]) {
      expect(catalogStatusLabels[key], key).toBeTruthy()
    }
  })

  it('deprecated/archived/blocked are non-requestable', () => {
    expect(nonRequestableCatalogStatuses.has('DEPRECATED')).toBe(true)
    expect(nonRequestableCatalogStatuses.has('ACTIVE')).toBe(false)
  })

  it('unknown / unspecified fall back', () => {
    expect(catalogStatusToKey(0)).toBe('UNKNOWN')
    expect(catalogStatusToKey(undefined)).toBe('UNKNOWN')
    expect(catalogStatusToKey(999)).toBe('UNKNOWN')
  })
})

describe('module / approval / migration status', () => {
  it('module status maps and labels', () => {
    const key = moduleStatusToKey(2)
    expect(key).toBe('VALIDATED')
    expect(moduleStatusLabels[key]).toBe('已校验')
    expect(moduleStatusLabels[moduleStatusToKey(4)]).toBe('已废弃')
  })

  it('approval run status maps and labels', () => {
    const key = approvalRunStatusToKey(1)
    expect(key).toBe('PENDING')
    expect(approvalRunStatusLabels[key]).toBe('待审批')
  })

  it('migration status maps and labels (LayerCatalogPage orange-tag regression)', () => {
    const key = migrationStatusToKey(1)
    expect(key).toBe('STABLE')
    expect(migrationStatusLabels[key]).toBe('稳定')
  })
})
