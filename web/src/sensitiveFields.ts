// sensitiveFields.ts: sensitive-input display logic (D51/D52 frontend half,
// spec web-frontend: 敏感字段不显示明文).
//
// The backend form schema declares a sensitive field with the password widget
// (`"ui:widget": "password"` inside the property). This module owns three
// pieces of pure display logic built on that declaration:
//   - passwordFields: WHICH fields are sensitive per the schema.
//   - sensitiveUiSchema: the RJSF uiSchema that makes @rjsf/antd render those
//     fields as masked password inputs (RJSF reads ui hints from uiSchema,
//     not from the JSON schema body).
//   - displayFormValues: the request-detail rendering — such fields ALWAYS
//     show "已隐藏". Values that carry a platform marker (secbox:v1: sealed,
//     <scrubbed>) are masked too, so no plaintext can ever reach the screen
//     even when the schema is unavailable. The API returns "" for sensitive
//     fields after step-2 wiring; masked markers cover the states before that.
//
// Everything here is a pure function of its arguments so vitest can pin the
// behavior without a running backend.

export interface FormSchemaLike {
  properties?: Record<string, any> | null
}

/** The fixed placeholder the detail page shows instead of a secret value. */
export const HIDDEN_PLACEHOLDER = '已隐藏'

/** Values starting with this prefix are sealed envelopes — never plaintext. */
export const SEALED_PREFIX = 'secbox:v1:'

/** The scrub placeholder written by migration 025 — the plaintext is gone. */
export const SCRUBBED_PLACEHOLDER = '<scrubbed>'

/**
 * Names of schema properties declared with the password widget, sorted.
 * A missing/empty schema yields [] (nothing is known to be sensitive).
 */
export function passwordFields(schema: FormSchemaLike | null | undefined): string[] {
  const props = schema?.properties ?? {}
  const out: string[] = []
  for (const [name, prop] of Object.entries(props)) {
    if (prop && prop['ui:widget'] === 'password') {
      out.push(name)
    }
  }
  return out.sort()
}

/**
 * RJSF uiSchema carrying the password-widget declarations. @rjsf/antd
 * registers PasswordWidget in its default registry and @rjsf/utils resolves
 * "password" for string-typed fields — the hint only needs to reach RJSF as
 * uiSchema because it does not read ui hints from the schema body.
 */
export function sensitiveUiSchema(
  schema: FormSchemaLike | null | undefined,
): Record<string, { 'ui:widget': 'password' }> {
  const out: Record<string, { 'ui:widget': 'password' }> = {}
  for (const name of passwordFields(schema)) {
    out[name] = { 'ui:widget': 'password' }
  }
  return out
}

/**
 * A value that must never be shown raw: sealed envelopes and the scrub
 * placeholder carry platform markers; everything else at a password-declared
 * key is masked by the schema rule anyway.
 */
function isHiddenValue(value: string): boolean {
  return value.startsWith(SEALED_PREFIX) || value === SCRUBBED_PLACEHOLDER
}

/**
 * Detail-page display values: password-declared fields (and any value with a
 * sealed/scrubbed marker) are replaced by HIDDEN_PLACEHOLDER; other values
 * pass through unchanged, including empty strings for ordinary fields.
 */
export function displayFormValues(
  schema: FormSchemaLike | null | undefined,
  values: Record<string, string> | null | undefined,
): Record<string, string> {
  const sensitive = new Set(passwordFields(schema))
  const out: Record<string, string> = {}
  for (const [name, value] of Object.entries(values ?? {})) {
    out[name] = sensitive.has(name) || isHiddenValue(value) ? HIDDEN_PLACEHOLDER : value
  }
  return out
}

/**
 * Field label for the detail page: the schema property's title when present,
 * falling back to the raw key (the frontend never invents business labels).
 */
export function formFieldLabel(
  schema: FormSchemaLike | null | undefined,
  name: string,
): string {
  const prop = schema?.properties?.[name]
  return (prop && typeof prop.title === 'string' && prop.title) || name
}
