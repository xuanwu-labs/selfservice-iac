import { describe, expect, it } from 'vitest'

import { missingPrimaryFields, normalizeFormSubmit, splitGoldenSchema } from './goldenForm'

// Real shape of the VPC form_schema_json (defaults extracted from variables.tf).
const vpcSchema = {
  type: 'object',
  required: ['vpc_cidr'],
  properties: {
    vpc_cidr: { type: 'string', description: 'VPC IPv4 CIDR 块' },
    vpc_name: { type: 'string', default: '', description: 'VPC 名称' },
    create: { type: 'boolean', default: true },
    enable_ipv6: { type: 'boolean', default: true },
    nexthop_type: { type: 'string', default: 'Instance' },
    vpc_description: { type: 'string', default: 'ACK cluster VPC managed by terraform' },
    ipv6_cidr_block: { type: 'string', default: '' },
  },
}

describe('splitGoldenSchema（黄金路径拆分：数据全部来自后端契约）', () => {
  it('primary = 必填 + 空串默认字段（模块 validation 常要求非空）', () => {
    const s = splitGoldenSchema(vpcSchema)
    expect(s.primary.required).toEqual(['vpc_cidr'])
    // vpc_name / ipv6_cidr_block 空串默认 → 主区引导填写（不强制）
    expect(Object.keys(s.primary.properties).sort()).toEqual(['ipv6_cidr_block', 'vpc_cidr', 'vpc_name'])
  })

  it('advanced = 有真实默认值的字段', () => {
    const s = splitGoldenSchema(vpcSchema)
    expect(s.advancedKeys).toEqual([
      'create', 'enable_ipv6', 'nexthop_type', 'vpc_description',
    ])
  })

  it('required 但带默认值的字段进 advanced（用户不必填）', () => {
    const s = splitGoldenSchema({
      required: ['name'],
      properties: { name: { type: 'string', default: 'web', title: '名称' } },
    })
    expect(s.primary.required).toEqual([])
    expect(s.advancedKeys).toEqual(['name'])
  })

  it('空 schema / 无 properties 安全', () => {
    const s = splitGoldenSchema(null)
    expect(s.primary.required).toEqual([])
    expect(s.advancedKeys).toEqual([])
  })
})

describe('normalizeFormSubmit（空串丢弃 → 模块默认生效）', () => {
  it('drops empty strings and undeclared keys, keeps the rest', () => {
    const out = normalizeFormSubmit(
      { vpc_cidr: '172.21.0.0/16', vpc_name: '', create: true, name: 'leak' },
      vpcSchema,
    )
    expect(out).toEqual({ vpc_cidr: '172.21.0.0/16', create: true })
  })
})

describe('missingPrimaryFields（提交防呆）', () => {
  const primary = splitGoldenSchema(vpcSchema).primary

  it('flags empty required fields by title', () => {
    expect(missingPrimaryFields({ vpc_cidr: '' }, primary)).toEqual(['vpc_cidr'])
    expect(missingPrimaryFields({}, primary)).toEqual(['vpc_cidr'])
  })

  it('returns empty when satisfied', () => {
    expect(missingPrimaryFields({ vpc_cidr: '10.0.0.0/16' }, primary)).toEqual([])
  })

  it('uses the property title when present', () => {
    const p = { required: ['cidr'], properties: { cidr: { type: 'string', title: '网段' } } }
    expect(missingPrimaryFields({}, p)).toEqual(['网段'])
  })
})

import { buildDefaultFormData } from './goldenForm'

describe('buildDefaultFormData（回填：全部默认值来自后端 schema）', () => {
  it('collects every property default, including empty strings', () => {
    const d = buildDefaultFormData({
      properties: {
        create: { type: 'boolean', default: true },
        vpc_name: { type: 'string', default: '' },
        vpc_cidr: { type: 'string' }, // no default
      },
    })
    expect(d).toEqual({ create: true, vpc_name: '' })
  })

  it('empty schema → empty map', () => {
    expect(buildDefaultFormData(null)).toEqual({})
  })
})
