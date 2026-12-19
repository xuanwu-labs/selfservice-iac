package catalog

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
)

// TestApplyDefaultsECSInstanceType pins the fallback ECS instance type. It
// has to be a type the Alicloud test zone sells, that accepts ESSD disks and
// the current public images, and that the ECS module's instance_type
// validation (no hyphen in the family segment) accepts. The previous value,
// ecs.s6.large, is not sold in cn-hangzhou-h; ecs.c6t.large is sold there
// but supports only specific images and requires KMS. Both made every ECS
// apply that fell back to them fail on the real cloud after approval.
func TestApplyDefaultsECSInstanceType(t *testing.T) {
	contract := &registry.Contract{Variables: []registry.ContractVariable{
		{Name: "instance_type", Type: "string", Default: ""},
		{Name: "image_id", Type: "string", Default: ""},
	}}

	raw, err := ApplyDefaults("ecs", contract, nil)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, "ecs.hfc6.large", got["instance_type"])
}

// TestApplyDefaultsCallerWins pins the precedence: catalog defaults supplied
// by the registrar win verbatim over the module-name fallback.
func TestApplyDefaultsCallerWins(t *testing.T) {
	contract := &registry.Contract{Variables: []registry.ContractVariable{
		{Name: "instance_type", Type: "string", Default: ""},
	}}

	raw, err := ApplyDefaults("ecs", contract, map[string]string{"instance_type": "ecs.hfg6.large"})
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, "ecs.hfg6.large", got["instance_type"])
}
