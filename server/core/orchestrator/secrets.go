// Package orchestrator — secrets.go: the unseal seam between a stored
// request and the runner (D51, spec request-orchestration 敏感值在执行期注入).
//
// ResolvePlanCtx turns the request's stored form values into
// terramate.PlanCtx.SecretVars: every value that carries the sealed envelope
// prefix (secbox:v1:*) is opened with the Box (AAD binds it to the variable
// name) and becomes TF_VAR_<name> at spawn time. Values that are NOT
// ciphertext — the migration-025 placeholder "<scrubbed>", legacy plaintext
// leftovers, empty strings — are skipped, never injected.
package orchestrator

import (
	"fmt"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/secrets"
)

// scrubbedPlaceholder is what migration 025 wrote over legacy plaintext. It
// is NOT ciphertext — unsealing must skip it (the request's secret is gone
// and the request must be re-created to obtain a working one).
const scrubbedPlaceholder = "<scrubbed>"

// unsealSecretVars builds the PlanCtx.SecretVars map: for each sensitive
// contract variable, a stored value that IsSealed is opened with box; the
// migration placeholder, empty values and legacy plaintext are skipped. A
// sealed value with a nil box, or a failed GCM open, returns an error — the
// error names the variable but never echoes the ciphertext.
func unsealSecretVars(
	contract *registry.Contract,
	formValues map[string]any,
	box *secrets.Box,
) (map[string]string, error) {
	if contract == nil || len(formValues) == 0 {
		return nil, nil
	}
	var out map[string]string
	for _, v := range contract.Variables {
		if !v.Sensitive {
			continue
		}
		raw, ok := formValues[v.Name]
		if !ok {
			continue
		}
		s, ok := raw.(string)
		if !ok || s == "" || !secrets.IsSealed(s) {
			// "<scrubbed>" and legacy plaintext are not ciphertext: nothing
			// to inject (terraform then takes the module's own default).
			continue
		}
		if box == nil {
			return nil, fmt.Errorf(
				"resolver: sensitive variable %q is sealed but no secret box is wired — refusing to proceed", v.Name)
		}
		plain, err := box.Open(v.Name, s)
		if err != nil {
			// Box.Open errors carry no ciphertext content (GCM verify only).
			return nil, fmt.Errorf("resolver: unseal sensitive variable %q failed (wrong key or corrupted data): %w", v.Name, err)
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[v.Name] = plain
	}
	return out, nil
}
