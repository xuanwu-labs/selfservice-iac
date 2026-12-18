// versionRef.ts: cleaning for the registration form's version field (W23 fix).
//
// The field is a searchable combobox over backend-fetched branches/tags whose
// display labels carry a decoration prefix (⑂ branch, 🏷 tag), and it also
// accepts free-typed refs (commit SHA, ref the backend failed to list — e.g.
// private repos or git@ URLs). Whatever reaches the field, the value submitted
// to RegisterModule must be the bare ref:
//   - decoration prefixes are display-only and must never leak into the
//     submitted value;
//   - surrounding whitespace from manual typing is trimmed;
//   - empty/whitespace-only means "use the default branch".

/** Decoration prefixes the dropdown labels may carry (see ModulesPage). */
const REF_PREFIXES = ['⑂', '🏷']

/**
 * Normalize the version field's committed value into the bare Git ref.
 * Returns '' for empty/whitespace input — callers treat '' as the default
 * branch (ModulesPage falls back to 'main', matching the backend default).
 */
export function normalizeVersionRef(input: string): string {
  let ref = (input ?? '').trim()
  for (const prefix of REF_PREFIXES) {
    // Prefix, optional emoji variation selector (U+FE0F), then separator.
    const re = new RegExp(`^${prefix}\\uFE0F?\\s*`)
    if (re.test(ref)) {
      ref = ref.replace(re, '')
      break
    }
  }
  return ref.trim()
}
