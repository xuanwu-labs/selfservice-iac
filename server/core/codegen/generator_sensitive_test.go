package codegen_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
)

// fakePlaintext is an obviously-fake password used in tests. It must NEVER
// appear in any generated file (D51: codegen never renders sensitive values).
const fakePlaintext = "Fake-Passw0rd-not-a-secret"

// lf normalizes CRLF (Windows checkout of the embedded .tmpl files — see
// .gitattributes, which does not cover *.tmpl) to LF so golden string
// comparisons are portable across platforms.
func lf(s string) string {
	return strings.ReplaceAll(s, "\r\n", "\n")
}

// TestGenerate_SensitiveVar_BecomesRootVariable pins the D51 codegen contract:
// a contract variable flagged sensitive=true is NEVER rendered as a literal.
// The module argument becomes var.<name> and the stack root module gains a
// variable "<name>" declaration with sensitive = true (spec: 敏感变量只留声明).
func TestGenerate_SensitiveVar_BecomesRootVariable(t *testing.T) {
	g := newGenerator()
	fs, err := g.Generate(context.Background(), codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer: "middleware", Tenant: "platform-default", Component: "rds", Env: "prod",
		},
		PathTemplate: tmplMiddleware,
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "instance_type", Type: "string", Required: true},
				{Name: "password", Type: "string", Sensitive: true, Required: true},
			},
			Outputs: []registry.ContractOutput{
				{Name: "rds_id", Description: "RDS instance ID"},
			},
		},
		Defaults:      map[string]any{"instance_type": "mysql.n2.large.1c"},
		FormValues:    map[string]any{"instance_type": "mysql.n2.large.1c", "password": fakePlaintext},
		Cardinality:   "single",
		ModuleSource:  "git::ssh://git@github.com/org/modules.git//atomic/rds?ref=abc123",
		ComponentName: "rds",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "cn-hangzhou"},
	})
	require.NoError(t, err)

	base := "middleware/platform-default/rds-prod"
	mainTF := string(fs[base+"/main.tf"])
	// The module argument is rewired to the root variable...
	assert.Contains(t, mainTF, "password = var.password")
	// ...and the plaintext never lands in main.tf.
	assert.NotContains(t, mainTF, fakePlaintext)

	// The stack root module declares the variable with sensitive = true.
	varTF := string(fs[base+"/variables.tf"])
	assert.Contains(t, varTF, `variable "password"`)
	assert.Contains(t, varTF, "type      = string")
	assert.Contains(t, varTF, "sensitive = true")
	assert.NotContains(t, varTF, fakePlaintext)

	// Whole FileSet scan: no generated file carries the user's value.
	for name, content := range fs {
		assert.NotContains(t, string(content), fakePlaintext,
			"generated file %s must not contain the sensitive plaintext", name)
	}
}

// TestGenerate_SensitiveVarProvidedOrNot_Identical pins determinism for the
// new path (spec scenario: 未填写敏感变量 — the artifact does not depend on
// whether a value was provided).
func TestGenerate_SensitiveVarProvidedOrNot_Identical(t *testing.T) {
	build := func(withValue bool) codegen.FileSet {
		g := newGenerator()
		formValues := map[string]any{"instance_type": "mysql.n2.large.1c"}
		if withValue {
			formValues["password"] = fakePlaintext
		}
		fs, err := g.Generate(context.Background(), codegen.CodegenInput{
			Meta: pathgenerator.StackMeta{
				Layer: "middleware", Tenant: "platform-default", Component: "rds", Env: "prod",
			},
			PathTemplate: tmplMiddleware,
			Contract: &registry.Contract{
				Variables: []registry.ContractVariable{
					{Name: "instance_type", Type: "string", Required: true},
					{Name: "password", Type: "string", Sensitive: true, Required: true},
				},
			},
			Defaults:      map[string]any{"instance_type": "mysql.n2.large.1c"},
			FormValues:    formValues,
			Cardinality:   "single",
			ModuleSource:  "git::ssh://git@github.com/org/modules.git//atomic/rds?ref=abc123",
			ComponentName: "rds",
			Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "cn-hangzhou"},
		})
		require.NoError(t, err)
		return fs
	}

	withValue := build(true)
	withoutValue := build(false)
	assert.Equal(t, withValue, withoutValue,
		"providing a sensitive value must not change the generated files")

	// Golden: the exact main.tf/variables.tf the rewiring must produce.
	base := "middleware/platform-default/rds-prod"
	mainTF := string(withoutValue[base+"/main.tf"])
	assert.Contains(t, mainTF, "password = var.password")
	assert.True(t, strings.Contains(mainTF, "instance_type"),
		"non-sensitive vars keep their literal rendering")
	varTF := string(withoutValue[base+"/variables.tf"])
	assert.Equal(t,
		"variable \"password\" {\n"+
			"  type      = string\n"+
			"  sensitive = true\n"+
			"}\n",
		lf(varTF), "variables.tf golden content drifted")
}

// TestGenerate_SensitiveVar_CarriesContractDefault pins the root-variable
// default rule (step-2 refinement): when the contract gives a sensitive
// variable a SCALAR default, the root variable declaration carries the SAME
// default — otherwise an unfilled-but-defaulted secret (ECS password = "")
// would hard-fail the plan with "No value for required variable" instead of
// falling back to the module's own default. User-FILLED values still never
// render anywhere; only the contract's declared default is carried.
func TestGenerate_SensitiveVar_CarriesContractDefault(t *testing.T) {
	g := newGenerator()
	fs, err := g.Generate(context.Background(), codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer: "middleware", Tenant: "platform-default", Component: "rds", Env: "prod",
		},
		PathTemplate: tmplMiddleware,
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "password", Type: "string", Sensitive: true, Default: ""},
			},
		},
		FormValues:    map[string]any{"password": fakePlaintext},
		Cardinality:   "single",
		ModuleSource:  "git::ssh://git@github.com/org/modules.git//atomic/rds?ref=abc123",
		ComponentName: "rds",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "cn-hangzhou"},
	})
	require.NoError(t, err)
	base := "middleware/platform-default/rds-prod"

	varTF := lf(string(fs[base+"/variables.tf"]))
	assert.Contains(t, varTF, "default   = \"\"", "contract default must be carried into the root variable")
	// The filled value still never renders anywhere.
	for name, content := range fs {
		assert.NotContains(t, string(content), fakePlaintext,
			"generated file %s must not contain the sensitive plaintext", name)
	}
	// Required-with-no-default keeps NO default line — pinned by
	// TestGenerate_SensitiveVarProvidedOrNot_Identical.
}

// TestGenerate_SensitiveVar_NonEmptyDefault_Errors pins the limit of the
// default rule: only the empty default ("" — "unset") is carried into the
// generated variables.tf. A non-empty default on a sensitive variable is a
// secret (or a placeholder for one) committed to the module repository;
// repeating it in the execution repository would put a sensitive literal in
// a generated file, which the code-generation spec forbids. The module has
// to drop the default; the error names the variable, never the value.
func TestGenerate_SensitiveVar_NonEmptyDefault_Errors(t *testing.T) {
	g := newGenerator()
	fs, err := g.Generate(context.Background(), codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer: "middleware", Tenant: "platform-default", Component: "rds", Env: "prod",
		},
		PathTemplate: tmplMiddleware,
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "password", Type: "string", Sensitive: true, Default: "changeme-fake"},
			},
		},
		Cardinality:   "single",
		ModuleSource:  "x",
		ComponentName: "rds",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "b", Region: "r"},
	})
	require.Error(t, err, "a non-empty default on a sensitive variable must be refused")
	assert.ErrorIs(t, err, codegen.ErrSensitiveDefaultNotEmpty)
	assert.Contains(t, err.Error(), "password", "the error names the variable")
	assert.NotContains(t, err.Error(), "changeme-fake", "the error never echoes the value")
	assert.Empty(t, fs, "nothing is generated for a refused contract")
}

// TestGenerate_SensitiveVar_DefaultKinds pins which contract defaults a
// sensitive variable may carry: the empty string only. Defaults of other
// scalar kinds are refused like any non-empty value, whatever their rendered
// shape.
func TestGenerate_SensitiveVar_DefaultKinds(t *testing.T) {
	tests := []struct {
		name    string
		deflt   any
		wantErr bool
	}{
		{name: "empty string is carried", deflt: "", wantErr: false},
		{name: "non-empty string is refused", deflt: "x", wantErr: true},
		{name: "number is refused", deflt: float64(0), wantErr: true},
		{name: "boolean is refused", deflt: false, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newGenerator()
			_, err := g.Generate(context.Background(), codegen.CodegenInput{
				Meta:         pathgenerator.StackMeta{Layer: "middleware", Tenant: "t", Component: "rds", Env: "prod"},
				PathTemplate: tmplMiddleware,
				Contract: &registry.Contract{
					Variables: []registry.ContractVariable{
						{Name: "password", Type: "string", Sensitive: true, Default: tt.deflt},
					},
				},
				Cardinality:   "single",
				ModuleSource:  "x",
				ComponentName: "rds",
				Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "b", Region: "r"},
			})
			if tt.wantErr {
				assert.ErrorIs(t, err, codegen.ErrSensitiveDefaultNotEmpty)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestGenerate_NoSensitiveVars_UnchangedOutput guards the compatibility rule:
// when the contract has NO sensitive variables the output must be exactly
// what the previous generator produced — in particular NO variables.tf file
// appears (existing golden behavior stays byte-identical).
func TestGenerate_NoSensitiveVars_UnchangedOutput(t *testing.T) {
	g := newGenerator()
	fs, err := g.Generate(context.Background(), codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer: "middleware", Tenant: "platform-default", Component: "rds", Env: "prod",
		},
		PathTemplate: tmplMiddleware,
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "instance_type", Type: "string", Required: true},
			},
		},
		Defaults:      map[string]any{"instance_type": "mysql.n2.large.1c"},
		Cardinality:   "single",
		ModuleSource:  "git::ssh://x//y?ref=z",
		ComponentName: "rds",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "b", Region: "r"},
	})
	require.NoError(t, err)
	base := "middleware/platform-default/rds-prod"
	assert.NotContains(t, fs, base+"/variables.tf",
		"no sensitive vars → no variables.tf (output unchanged)")
	mainTF := string(fs[base+"/main.tf"])
	assert.NotContains(t, mainTF, "var.")
	assert.Contains(t, mainTF, "instance_type = \"mysql.n2.large.1c\"")
}

// TestGenerate_MapCardinality_PerInstanceSensitiveField_Errors pins the D51
// "不做" rule: a sensitive variable that belongs to per-instance fields under
// map cardinality must fail generation with a clear error and produce NO
// files (no downgrade to a literal).
func TestGenerate_MapCardinality_PerInstanceSensitiveField_Errors(t *testing.T) {
	build := func() (codegen.FileSet, error) {
		g := newGenerator()
		return g.Generate(context.Background(), codegen.CodegenInput{
			Meta: pathgenerator.StackMeta{
				Layer: "application", Tenant: "platform-default", Team: "team-a",
				Space: "orders", Component: "ecs", Env: "prod",
			},
			PathTemplate: tmplApplication,
			Contract: &registry.Contract{
				Variables: []registry.ContractVariable{
					{Name: "instance_type", Type: "string", Required: true},
					{Name: "password", Type: "string", Sensitive: true, Required: true},
				},
			},
			FormValues:  map[string]any{},
			Cardinality: "map",
			Instances: []map[string]any{
				{"name": "web", "instance_type": "ecs.g7.large", "password": fakePlaintext},
				{"name": "api", "instance_type": "ecs.g7.xlarge"},
			},
			InstanceKey:   "name",
			ModuleSource:  "git::ssh://git@github.com/org/modules.git//atomic/ecs?ref=abc123",
			ComponentName: "ecs",
			Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "cn-hangzhou"},
		})
	}

	fs, err := build()
	require.Error(t, err, "per-instance sensitive field must fail generation")
	assert.Contains(t, err.Error(), "password")
	assert.Nil(t, fs, "no files may be produced when generation fails")
}

// TestGenerate_MapCardinality_SharedSensitiveField_Ok pins the boundary of
// the map-cardinality error: a sensitive variable that is NOT per-instance
// (stack-shared) is fine — it renders as var.<name> for every instance.
func TestGenerate_MapCardinality_SharedSensitiveField_Ok(t *testing.T) {
	g := newGenerator()
	fs, err := g.Generate(context.Background(), codegen.CodegenInput{
		Meta: pathgenerator.StackMeta{
			Layer: "application", Tenant: "platform-default", Team: "team-a",
			Space: "orders", Component: "ecs", Env: "prod",
		},
		PathTemplate: tmplApplication,
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "instance_type", Type: "string", Required: true},
				{Name: "password", Type: "string", Sensitive: true, Required: true},
			},
		},
		FormValues:  map[string]any{"password": fakePlaintext},
		Cardinality: "map",
		Instances: []map[string]any{
			{"name": "web", "instance_type": "ecs.g7.large"},
			{"name": "api", "instance_type": "ecs.g7.xlarge"},
		},
		InstanceKey:   "name",
		ModuleSource:  "git::ssh://git@github.com/org/modules.git//atomic/ecs?ref=abc123",
		ComponentName: "ecs",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "cn-hangzhou"},
	})
	require.NoError(t, err)

	base := "application/platform-default/team-a/orders/ecs-prod"
	mainTF := string(fs[base+"/main.tf"])
	assert.Contains(t, mainTF, "password = var.password")
	assert.NotContains(t, mainTF, fakePlaintext)

	// Whole FileSet scan: the plaintext must not land anywhere.
	for name, content := range fs {
		assert.NotContains(t, string(content), fakePlaintext,
			"generated file %s must not contain the sensitive plaintext", name)
	}
}

// TestProvenanceSnapshot_MasksSensitiveValues pins the audit-snapshot rule
// (spec scenario: 溯源快照不回显): values belonging to sensitive contract
// variables are recorded as the fixed placeholder <secret> in form_values,
// defaults and governance, while non-sensitive values are kept verbatim. The
// caller's input maps must not be mutated.
func TestProvenanceSnapshot_MasksSensitiveValues(t *testing.T) {
	in := codegen.CodegenInput{
		ComponentName: "rds",
		Cardinality:   "single",
		Contract: &registry.Contract{
			Variables: []registry.ContractVariable{
				{Name: "password", Type: "string", Sensitive: true},
				{Name: "instance_type", Type: "string"},
			},
		},
		Defaults:   map[string]any{"password": "Fake-Default-password", "instance_type": "small"},
		FormValues: map[string]any{"password": fakePlaintext, "instance_type": "large"},
		Governance: map[string]any{"password": "Fake-Governance-password"},
	}

	snap := in.ProvenanceSnapshot()

	assert.Equal(t, "<secret>", snap["form_values"].(map[string]any)["password"])
	assert.Equal(t, "large", snap["form_values"].(map[string]any)["instance_type"])
	assert.Equal(t, "<secret>", snap["defaults"].(map[string]any)["password"])
	assert.Equal(t, "small", snap["defaults"].(map[string]any)["instance_type"])
	assert.Equal(t, "<secret>", snap["governance"].(map[string]any)["password"])

	// The snapshot must not touch the caller's maps (resolved_params_json is
	// persisted next to code that still needs the raw inputs).
	assert.Equal(t, fakePlaintext, in.FormValues["password"])
	assert.Equal(t, "Fake-Default-password", in.Defaults["password"])
}

// TestGenerate_SensitiveVar_TypeFromContract pins the type mapping: the root
// variable takes the contract's declared Terraform type expression verbatim;
// an empty contract type falls back to string.
func TestGenerate_SensitiveVar_TypeFromContract(t *testing.T) {
	cases := []struct {
		name     string
		contract string
		want     string
	}{
		{"explicit string", "string", "type      = string"},
		{"number type", "number", "type      = number"},
		{"complex type verbatim", "map(string)", "type      = map(string)"},
		{"empty falls back to string", "", "type      = string"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			g := newGenerator()
			fs, err := g.Generate(context.Background(), codegen.CodegenInput{
				Meta: pathgenerator.StackMeta{
					Layer: "middleware", Tenant: "p", Component: "rds", Env: "prod",
				},
				PathTemplate: tmplMiddleware,
				Contract: &registry.Contract{
					Variables: []registry.ContractVariable{
						{Name: "password", Type: tc.contract, Sensitive: true, Required: true},
					},
				},
				Cardinality:   "single",
				ModuleSource:  "x",
				ComponentName: "rds",
				Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "b", Region: "r"},
			})
			require.NoError(t, err)
			varTF := string(fs["middleware/p/rds-prod/variables.tf"])
			assert.Contains(t, varTF, tc.want)
		})
	}
}
