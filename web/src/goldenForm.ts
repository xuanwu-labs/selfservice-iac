// goldenForm.ts: golden-path form splitting (W15).
//
// Principles (per product decision):
//   - The frontend stores NO business data. Every default shown comes from
//     the backend contract (extracted from the module's variables.tf at
//     registration, carried in form_schema_json properties[].default).
//   - Golden path = the user MUST fill ONLY fields that are required AND have
//     no usable default. Everything else (fields whose variables.tf declared
//     a default) renders pre-filled and editable, but collapsed under
//     "advanced" so the default path stays minimal.
//   - Empty-string values are dropped at submit so module-side defaults
//     apply verbatim.

export interface GoldenSplit {
  /** Schema containing only required-without-default properties. */
  primary: { type: 'object'; properties: Record<string, unknown>; required: string[] }
  /** Schema containing properties that carry a usable default. */
  advanced: { type: 'object'; properties: Record<string, unknown>; required: string[] }
  /** Names shown in the collapsed advanced section (order preserved). */
  advancedKeys: string[]
}

function hasUsableDefault(prop: any): boolean {
  return prop && prop.default !== undefined && prop.default !== '' && prop.default !== null
}

// Modules sometimes declare `default = ""` for variables that their own
// validation then REQUIRES to be non-empty (e.g. vpc_cidr). An empty-string
// default is therefore NOT a usable default: the field belongs in the
// primary section (guided input, still only enforced when required).
function hasAnyDefault(prop: any): boolean {
  return prop && prop.default !== undefined && prop.default !== null
}

/**
 * Splits a form schema (from form_schema_json) into primary (must fill) and
 * advanced (defaults pre-filled). Pure function of the backend schema — no
 * frontend-side business values.
 */
export function splitGoldenSchema(schema: {
  properties?: Record<string, any>
  required?: string[]
} | null | undefined): GoldenSplit {
  const props = schema?.properties ?? {}
  const required = new Set(schema?.required ?? [])

  const primaryProps: Record<string, unknown> = {}
  const advancedProps: Record<string, unknown> = {}
  const primaryRequired: string[] = []

  for (const [key, prop] of Object.entries(props)) {
    if (required.has(key) && !hasUsableDefault(prop)) {
      primaryProps[key] = prop
      primaryRequired.push(key)
    } else if (hasUsableDefault(prop)) {
      // Real default (from variables.tf) — pre-filled, collapsed, editable.
      advancedProps[key] = prop
    } else {
      // No default at all (or empty-string default, which module validation
      // may require) — show it in the primary section as guided input.
      primaryProps[key] = prop
    }
  }

  return {
    primary: { type: 'object', properties: primaryProps, required: primaryRequired },
    advanced: { type: 'object', properties: advancedProps, required: [] },
    advancedKeys: Object.keys(advancedProps),
  }
}

/**
 * Submit-time normalization: drop empty-string values so module defaults
 * apply, and keep only keys declared in the given schema.
 */
export function normalizeFormSubmit(
  formData: Record<string, unknown>,
  schema: { properties?: Record<string, unknown> } | null | undefined,
): Record<string, unknown> {
  const props = schema?.properties
  if (!props) return {}
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(formData || {})) {
    if (!(k in props)) continue
    if (v === '' || v === null || v === undefined) continue
    out[k] = v
  }
  return out
}

/**
 * Validation for the golden path: every primary required field must be
 * non-empty. Returns the list of offending field titles (for a fail-loud
 * message); empty list = ok.
 */
export function missingPrimaryFields(
  formData: Record<string, unknown>,
  primary: { properties?: Record<string, any>; required?: string[] },
): string[] {
  const missing: string[] = []
  for (const key of primary.required ?? []) {
    const v = formData?.[key]
    if (v === undefined || v === null || v === '') {
      const title = primary.properties?.[key]?.title || key
      missing.push(String(title))
    }
  }
  return missing
}

/**
 * The pre-fill map for the whole form: every property's backend-provided
 * default (S1 module default already overridden by S2 catalog defaults at
 * GetCatalogItem time). Drives both the initial backfill and the
 * "restore defaults" action — the frontend never invents values.
 */
export function buildDefaultFormData(schema: {
  properties?: Record<string, any>
} | null | undefined): Record<string, unknown> {
  const out: Record<string, unknown> = {}
  for (const [k, prop] of Object.entries(schema?.properties ?? {})) {
    if (prop && prop.default !== undefined) out[k] = prop.default
  }
  return out
}
