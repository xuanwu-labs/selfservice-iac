// Package terramate — planctx.go: logging redaction for PlanCtx (D51).
//
// PlanCtx.SecretVars holds UNSEALED sensitive variable values for the
// subprocess env. Those values must never reach a log line, an error message
// or a debug dump, so the type implements every formatting hook Go and zap
// can reach for:
//
//	fmt %v / %+v  → String()
//	fmt %#v       → GoString()
//	encoding/json → MarshalJSON()  (also the zap reflect fallback)
//	zap structured → MarshalLogObject()
//
// Every hook renders SecretVars as a redacted COUNT (plus the variable NAMES,
// which are schema identifiers, in the fmt hooks). The methods use VALUE
// receivers so both PlanCtx and *PlanCtx redact everywhere.
package terramate

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.uber.org/zap/zapcore"
)

// redactedSecretVars renders the SecretVars map without any value:
// "<redacted:2 password,token>" — count first, names after. Empty map:
// "<redacted:0>".
func redactedSecretVars(m map[string]string) string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("<redacted:")
	b.WriteString(strconv.Itoa(len(names)))
	if len(names) > 0 {
		b.WriteString(" ")
		b.WriteString(strings.Join(names, ","))
	}
	b.WriteString(">")
	return b.String()
}

// String implements fmt.Stringer (covers %v and %+v).
func (p PlanCtx) String() string {
	return fmt.Sprintf(
		"PlanCtx{CloudAccountID:%d Region:%s ProviderEnvPrefix:%s StateBackendCredentialID:%d SecretVars:%s}",
		p.CloudAccountID, p.Region, p.ProviderEnvPrefix, p.StateBackendCredentialID,
		redactedSecretVars(p.SecretVars))
}

// GoString implements fmt.GoStringer (covers %#v).
func (p PlanCtx) GoString() string {
	return fmt.Sprintf(
		"terramate.PlanCtx{CloudAccountID:%d Region:%q ProviderEnvPrefix:%q StateBackendCredentialID:%d SecretVars:%s}",
		p.CloudAccountID, p.Region, p.ProviderEnvPrefix, p.StateBackendCredentialID,
		redactedSecretVars(p.SecretVars))
}

// redactedJSON is the JSON shape of PlanCtx: SecretVars reduced to a count.
type redactedJSON struct {
	CloudAccountID           int64  `json:"cloud_account_id"`
	Region                   string `json:"region,omitempty"`
	ProviderEnvPrefix        string `json:"provider_env_prefix,omitempty"`
	StateBackendCredentialID int64  `json:"state_backend_credential_id"`
	SecretVarsCount          int    `json:"secret_vars_count"`
}

// MarshalJSON replaces the default struct marshaler so JSON dumps (error
// wrappers, debug endpoints, zap's reflect fallback) cannot carry values.
func (p PlanCtx) MarshalJSON() ([]byte, error) {
	return json.Marshal(redactedJSON{
		CloudAccountID:           p.CloudAccountID,
		Region:                   p.Region,
		ProviderEnvPrefix:        p.ProviderEnvPrefix,
		StateBackendCredentialID: p.StateBackendCredentialID,
		SecretVarsCount:          len(p.SecretVars),
	})
}

// MarshalLogObject makes PlanCtx a zapcore.ObjectMarshaler so zap.Object (and
// zap.Any's object path) logs the redacted view.
func (p PlanCtx) MarshalLogObject(enc zapcore.ObjectEncoder) error {
	enc.AddInt64("cloud_account_id", p.CloudAccountID)
	if p.Region != "" {
		enc.AddString("region", p.Region)
	}
	if p.ProviderEnvPrefix != "" {
		enc.AddString("provider_env_prefix", p.ProviderEnvPrefix)
	}
	enc.AddInt64("state_backend_credential_id", p.StateBackendCredentialID)
	enc.AddInt("secret_vars_count", len(p.SecretVars))
	return nil
}
