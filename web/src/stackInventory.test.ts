import { describe, expect, it } from 'vitest'

import {
  MASKED_OUTPUT,
  ROOT_MODULE_LABEL,
  stackInventoryDetail,
  type StackInventoryInput,
} from './stackInventory'

// Pins the detail-drawer view model (mvp-close-out 4.7/4.8): what the
// resource-inventory drawer displays for a stack — output values (sensitive
// ones masked), resource rows, whether inventory was ever captured, and the
// last-request / commit identities for the links. The drawer component must
// render from this model, never re-derive masking itself.
describe('stackInventoryDetail（清单详情抽屉视图模型）', () => {
  it('missing / null stack degrades to the not-captured "暂无" state', () => {
    for (const input of [undefined, null]) {
      const d = stackInventoryDetail(input as StackInventoryInput | null)
      expect(d.captured).toBe(false)
      expect(d.outputs).toEqual([])
      expect(d.resources).toEqual([])
      expect(d.lastRequestId).toBe('')
      expect(d.commit).toBe('')
    }
  })

  it('a stack without inventory_captured_at is reported as not captured', () => {
    const d = stackInventoryDetail({
      inventoryCapturedAt: '',
      outputs: [{ name: 'vpc_id', value: '"vpc-1"', sensitive: false }],
      resources: [{ type: 'alicloud_vpc', name: 'main', module: '', index: '', attributes: { id: 'vpc-1' } }],
    })
    expect(d.captured).toBe(false)
  })

  it('a stack with inventory_captured_at is reported as captured', () => {
    const d = stackInventoryDetail({ inventoryCapturedAt: '2026-12-19T08:30:00Z' })
    expect(d.captured).toBe(true)
  })

  it('sensitive outputs are masked — the real value must never reach the model', () => {
    const d = stackInventoryDetail({
      outputs: [
        { name: 'db_password', value: '', sensitive: true },
        { name: 'vpc_id', value: '"vpc-1"', sensitive: false },
      ],
    })
    expect(d.outputs).toHaveLength(2)
    expect(d.outputs[0]).toEqual({ name: 'db_password', display: MASKED_OUTPUT, sensitive: true })
    expect(JSON.stringify(d.outputs)).not.toContain('secret-never-stored')
    expect(d.outputs[1]).toEqual({ name: 'vpc_id', display: '"vpc-1"', sensitive: false })
  })

  it('resource rows map module/index placeholders and carry attributes in order', () => {
    const d = stackInventoryDetail({
      resources: [
        {
          type: 'alicloud_vswitch',
          name: 'main',
          module: 'module.vpc',
          index: '',
          attributes: { id: 'vsw-1', cidr_block: '10.0.0.0/24' },
        },
        {
          type: 'alicloud_instance',
          name: 'app',
          module: '',
          index: '0',
          attributes: undefined,
        },
      ],
    })
    expect(d.resources).toHaveLength(2)

    expect(d.resources[0].module).toBe('module.vpc')
    expect(d.resources[0].index).toBe('—')
    expect(d.resources[0].attributes).toEqual([
      { key: 'id', value: 'vsw-1' },
      { key: 'cidr_block', value: '10.0.0.0/24' },
    ])

    expect(d.resources[1].module).toBe(ROOT_MODULE_LABEL)
    expect(d.resources[1].index).toBe('0')
    expect(d.resources[1].attributes).toEqual([])

    // row keys stay distinct so the antd table never mixes rows
    expect(d.resources[0].key).not.toBe(d.resources[1].key)
  })

  it('lastRequestId and commit pass through for the drawer links', () => {
    const d = stackInventoryDetail({
      lastRequestId: '4611686018427387904',
      pinnedCommit: 'abcdef1234567890',
    })
    expect(d.lastRequestId).toBe('4611686018427387904')
    expect(d.commit).toBe('abcdef1234567890')
  })
})
