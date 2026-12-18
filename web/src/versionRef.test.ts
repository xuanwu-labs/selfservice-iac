import { describe, expect, it } from 'vitest'

import { normalizeVersionRef } from './versionRef'

// Seam A: the registration form's version field accepts both dropdown picks
// (whose display labels carry a decoration prefix) and free-typed refs. This
// is the last stop before the value reaches registerModule, so whatever ends
// up in the field must come out clean.
describe('normalizeVersionRef（版本字段提交值清洗）', () => {
  it('strips the branch decoration prefix (⑂ ) from a dropdown label', () => {
    expect(normalizeVersionRef('⑂ main')).toBe('main')
  })

  it('strips the tag decoration prefix (🏷 ) from a dropdown label', () => {
    expect(normalizeVersionRef('🏷 v1.0.0')).toBe('v1.0.0')
  })

  it('trims surrounding whitespace from a manually typed ref', () => {
    expect(normalizeVersionRef('  abc123 ')).toBe('abc123')
  })

  it('maps empty or whitespace-only input to "" (means default branch)', () => {
    expect(normalizeVersionRef('')).toBe('')
    expect(normalizeVersionRef('   ')).toBe('')
  })

  it('leaves a plain ref untouched', () => {
    expect(normalizeVersionRef('release/1.2')).toBe('release/1.2')
    expect(normalizeVersionRef('main')).toBe('main')
  })
})
