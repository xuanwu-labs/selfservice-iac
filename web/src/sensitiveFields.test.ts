import { describe, expect, it } from 'vitest'

import { displayFormValues, formFieldLabel, passwordFields, sensitiveUiSchema } from './sensitiveFields'

// ECS-like form schema: password is declared with the password widget; other
// properties are ordinary inputs.
const ecsSchema = {
  type: 'object',
  required: ['instance_type', 'password'],
  properties: {
    instance_type: { type: 'string', title: '实例规格', description: 'ECS 实例类型' },
    password: { type: 'string', title: '密码', 'ui:widget': 'password' },
    image_id: { type: 'string', default: '' },
  },
}

describe('passwordFields（schema 里以密码控件声明的字段）', () => {
  it('returns the names declaring ui:widget password, sorted', () => {
    expect(passwordFields(ecsSchema)).toEqual(['password'])
  })

  it('ignores other widget values and empty schemas', () => {
    expect(
      passwordFields({
        properties: {
          a: { type: 'string', 'ui:widget': 'textarea' },
          b: { type: 'string' },
        },
      }),
    ).toEqual([])
    expect(passwordFields(null)).toEqual([])
    expect(passwordFields({})).toEqual([])
  })
})

describe('sensitiveUiSchema（把 schema 内嵌的 ui:widget 提示转成 RJSF uiSchema）', () => {
  it('emits { ui:widget: password } entries for password-declared fields', () => {
    expect(sensitiveUiSchema(ecsSchema)).toEqual({
      password: { 'ui:widget': 'password' },
    })
  })

  it('empty schema yields an empty uiSchema', () => {
    expect(sensitiveUiSchema(null)).toEqual({})
  })
})

describe('displayFormValues（详情页表单值显示：这类字段显示已隐藏）', () => {
  it('masks password-declared fields regardless of the stored value', () => {
    const shown = displayFormValues(ecsSchema, {
      password: 'Fake-Plaintext-从旧数据读出',
      instance_type: 'ecs.g7.large',
      image_id: 'm-aaa',
    })
    expect(shown).toEqual({
      password: '已隐藏',
      instance_type: 'ecs.g7.large',
      image_id: 'm-aaa',
    })
  })

  it('masks sealed (secbox:v1:) and scrubbed (<scrubbed>) values even without a schema', () => {
    const values = {
      password: 'secbox:v1:AAAA-base64-blob',
      token: '<scrubbed>',
      note: '普通值',
    }
    const shown = displayFormValues(null, values)
    expect(shown).toEqual({ password: '已隐藏', token: '已隐藏', note: '普通值' })
  })

  it('empty-schema + plain values pass through untouched', () => {
    const values = { a: '1', b: '' }
    expect(displayFormValues(null, values)).toEqual({ a: '1', b: '' })
  })
})

describe('formFieldLabel（字段标签：优先 schema title，回退键名）', () => {
  it('uses the schema title when present', () => {
    expect(formFieldLabel(ecsSchema, 'password')).toBe('密码')
    expect(formFieldLabel(ecsSchema, 'instance_type')).toBe('实例规格')
  })

  it('falls back to the raw key when the schema is missing', () => {
    expect(formFieldLabel(null, 'password')).toBe('password')
    expect(formFieldLabel({}, 'image_id')).toBe('image_id')
  })
})
