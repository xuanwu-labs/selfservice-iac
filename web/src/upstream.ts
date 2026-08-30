// upstream.ts: pure helpers for the W11 upstream-stack selection flow.
//
// The form carries dependency selections as meta fields named
// `__upstream_<variable_name>`. The proto contract
// (CreateRequestRequest.selected_upstream_stacks) is keyed by the BARE
// variable_name — the prefix must be stripped before sending, otherwise the
// resolver ignores the user's choice and falls back to auto-select.

const UPSTREAM_PREFIX = '__upstream_'

/**
 * Extracts {variable_name: stack_id} from form meta values.
 * Keys not starting with the prefix (and empty values) are ignored;
 * the prefix is stripped so the map matches the proto contract.
 */
export function extractUpstreamSelections(
  meta: Record<string, unknown> | object,
): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [key, value] of Object.entries(meta || {})) {
    if (!key.startsWith(UPSTREAM_PREFIX)) continue
    const v = value == null ? '' : String(value)
    if (v === '') continue
    out[key.slice(UPSTREAM_PREFIX.length)] = v
  }
  return out
}

export interface UpstreamDependency {
  /** module variable the platform injects, e.g. "vpc_id" */
  variableName: string
  /** whether the dependency is mandatory */
  required?: boolean
  /** display metadata from ListUpstreamStacks */
  dependsOnLayer?: string
  dependsOnModule?: string
  /** candidate upstream stacks the user can pick from */
  candidates?: { id: string }[]
}

/**
 * A REQUIRED dependency with ZERO candidates cannot be satisfied — the form
 * must block submission with guidance ("请先申请上游资源") instead of letting
 * the request die server-side at resolution time.
 */
export function unsatisfiableDependencies(deps: UpstreamDependency[]): UpstreamDependency[] {
  return (deps || []).filter((d) => d.required && (d.candidates?.length ?? 0) === 0)
}

/**
 * Strips form keys that are NOT properties of the current JSON schema.
 * RJSF initializes formData against a fallback schema (name/notes) before the
 * real form_schema_json arrives; those stale keys would otherwise be
 * submitted and render as Unsupported module arguments (W14, found by GUI
 * E2E). Only keys present in schema.properties survive.
 */
export function filterFormDataBySchema(
  formData: Record<string, unknown>,
  schema: { properties?: Record<string, unknown> } | null | undefined,
): Record<string, unknown> {
  const props = schema?.properties
  if (!props) return {}
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(formData || {})) {
    if (k in props) out[k] = v
  }
  return out
}
