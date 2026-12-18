import { describe, expect, it } from 'vitest'

import { toStackResource } from './api'

// toStackResource maps the proto Stack to the row the resource page renders.
// created_at / updated_at were declared on the row type but never mapped, so
// the inventory's "deployed at" column stayed empty even once the backend
// began sending them.
describe('toStackResource', () => {
  it('carries the row timestamps the API sends', () => {
    const row = toStackResource({
      id: '1',
      component: 'vpc',
      createdAt: '2026-12-19T04:06:11+08:00',
      updatedAt: '2026-12-19T04:09:11+08:00',
    })
    expect(row.createdAt).toBe('2026-12-19T04:06:11+08:00')
    expect(row.updatedAt).toBe('2026-12-19T04:09:11+08:00')
  })

  it('leaves the timestamps empty when the API sends none', () => {
    const row = toStackResource({ id: '2', component: 'vpc' })
    expect(row.createdAt).toBe('')
    expect(row.updatedAt).toBe('')
  })

  it('normalizes the migration status to the short key the page labels', () => {
    const row = toStackResource({ id: '3', component: 'vpc', migrationStatus: 'STACK_MIGRATION_STATUS_STABLE' })
    expect(row.migrationStatus).toBe('STABLE')
  })
})
