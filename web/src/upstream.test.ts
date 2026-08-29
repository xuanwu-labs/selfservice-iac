import { describe, expect, it } from 'vitest'

import { extractUpstreamSelections, unsatisfiableDependencies } from './upstream'

describe('extractUpstreamSelections (proto contract: bare variable names)', () => {
  it('strips the __upstream_ prefix', () => {
    const got = extractUpstreamSelections({
      __upstream_vpc_id: '881663764175257600',
      __upstream_vswitch_id: '42',
      vpc_cidr: '172.20.0.0/16',
    })
    expect(got).toEqual({ vpc_id: '881663764175257600', vswitch_id: '42' })
  })

  it('ignores empty values and non-prefixed keys', () => {
    expect(extractUpstreamSelections({ __upstream_vpc_id: '', name: 'x' })).toEqual({})
    expect(extractUpstreamSelections({})).toEqual({})
    expect(extractUpstreamSelections(null as never)).toEqual({})
  })
})

describe('unsatisfiableDependencies (required deps must have candidates)', () => {
  it('flags required deps with zero candidates', () => {
    const got = unsatisfiableDependencies([
      { variableName: 'vpc_id', required: true, candidates: [] },
      { variableName: 'vswitch_id', required: true, candidates: [{ id: '1' }] },
      { variableName: 'optional', required: false, candidates: [] },
    ])
    expect(got.map((d) => d.variableName)).toEqual(['vpc_id'])
  })

  it('treats missing candidates as unsatisfiable for required deps', () => {
    const got = unsatisfiableDependencies([{ variableName: 'vpc_id', required: true }])
    expect(got).toHaveLength(1)
  })

  it('returns empty for satisfied or optional-only lists', () => {
    expect(
      unsatisfiableDependencies([
        { variableName: 'a', required: true, candidates: [{ id: '1' }] },
        { variableName: 'b', required: false },
      ]),
    ).toEqual([])
  })
})
