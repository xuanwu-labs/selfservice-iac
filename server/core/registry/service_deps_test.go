package registry

// Tests for the RegisterModule dependency-declaration seam (W7-C governance):
// invalid declarations (self-reference / unknown variable / unknown upstream
// module / unknown output key) must persist NOTHING and return
// ErrInvalidDependencyDeclarations; valid declarations persist exactly one
// module_dependencies row. Runs fully in-memory via hand-written fakes for
// the consumer-side repo interfaces (no Docker / Postgres needed).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/adapters/git"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	"github.com/xuanwu-labs/selfservice-iac/server/internal/utils"
	"github.com/xuanwu-labs/selfservice-iac/server/pkg/db/generated"
)

// stubGitForDeps is a GitProvider fake whose Clone materializes a minimal
// module (one variable "vpc_id", one output) into the clone destination, so
// ContractExtractor parses a contract with a known variable surface.
type stubGitForDeps struct{}

func (s *stubGitForDeps) Clone(_ context.Context, _, _, dest string, _ *git.CloneAuth) error {
	variablesTf := `variable "vpc_id" {
  type = string
}
`
	if err := os.WriteFile(filepath.Join(dest, "variables.tf"), []byte(variablesTf), 0o644); err != nil {
		return err
	}
	outputsTf := `output "module_name" {
  value = "stub"
}
`
	return os.WriteFile(filepath.Join(dest, "outputs.tf"), []byte(outputsTf), 0o644)
}

func (s *stubGitForDeps) Fetch(context.Context, string) error { return nil }

func (s *stubGitForDeps) CommitSHA(context.Context, string) (string, error) {
	return "stubsha0123456789", nil
}

func (s *stubGitForDeps) ListRefs(context.Context, string, *git.CloneAuth) ([]string, []string, error) {
	return nil, nil, errors.New("stubGitForDeps: ListRefs not implemented")
}

// Compile-time check.
var _ git.GitProvider = (*stubGitForDeps)(nil)

// stubModuleRepo records RegisterOrBumpVersion calls so tests can assert
// nothing was persisted on the rejection paths.
type stubModuleRepo struct {
	regCalls int
	regErr   error
}

func (f *stubModuleRepo) RegisterOrBumpVersion(
	context.Context, generated.CreateModuleParams, generated.CreateModuleVersionParams,
) (generated.Module, generated.ModuleVersion, error) {
	f.regCalls++
	if f.regErr != nil {
		return generated.Module{}, generated.ModuleVersion{}, f.regErr
	}
	return generated.Module{ID: 101}, generated.ModuleVersion{ID: 202}, nil
}

func (f *stubModuleRepo) SetGitCredential(context.Context, int64, int64) error { return nil }

// stubDepRepo records Create calls — the rows that would land in
// module_dependencies.
type stubDepRepo struct {
	created []generated.CreateModuleDependencyParams
}

func (f *stubDepRepo) Create(_ context.Context, arg generated.CreateModuleDependencyParams) (generated.ModuleDependency, error) {
	f.created = append(f.created, arg)
	return generated.ModuleDependency{ID: arg.ID}, nil
}

// newDepsTestService wires a RegistryService against the in-memory fakes.
func newDepsTestService(t *testing.T) (*RegistryService, *stubModuleRepo, *stubDepRepo) {
	t.Helper()
	require.NoError(t, utils.Init(0, 0), "snowflake id generator must init")
	mods := &stubModuleRepo{}
	deps := &stubDepRepo{}
	svc := &RegistryService{
		moduleRepo: mods,
		depRepo:    deps,
		git:        &stubGitForDeps{},
		extractor:  NewContractExtractor(),
	}
	return svc, mods, deps
}

func TestRegistryService_RegisterModule_DependencyDeclarations(t *testing.T) {
	upstreams := []UpstreamOutput{
		{ModuleName: "vpc", Layer: "global", OutputKey: "vpc_id"},
	}

	tests := []struct {
		name            string
		selfName        string
		deps            []ModuleDependencyInput
		upstreams       []UpstreamOutput
		wantSentinel    error // nil = expect success
		wantMsgContains string
		wantDeps        int
	}{
		{
			name:     "valid declaration persists exactly one dependency",
			selfName: "rds",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnLayer:  "global",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
				Required:        true,
			}},
			upstreams: upstreams,
			wantDeps:  1,
		},
		{
			name:     "self reference rejects before any persistence",
			selfName: "vpc",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
			}},
			upstreams:       upstreams,
			wantSentinel:    ErrInvalidDependencyDeclarations,
			wantMsgContains: "自引用",
		},
		{
			name:     "unknown variable rejects before any persistence",
			selfName: "rds",
			deps: []ModuleDependencyInput{{
				VariableName:    "not_a_var",
				DependsOnModule: "vpc",
				OutputKey:       "vpc_id",
			}},
			upstreams:       upstreams,
			wantSentinel:    ErrInvalidDependencyDeclarations,
			wantMsgContains: "not_a_var",
		},
		{
			name:     "unknown upstream module rejects before any persistence",
			selfName: "rds",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "ghost-module",
				OutputKey:       "vpc_id",
			}},
			upstreams:       upstreams,
			wantSentinel:    ErrInvalidDependencyDeclarations,
			wantMsgContains: "ghost-module",
		},
		{
			name:     "unknown output key rejects before any persistence",
			selfName: "rds",
			deps: []ModuleDependencyInput{{
				VariableName:    "vpc_id",
				DependsOnModule: "vpc",
				OutputKey:       "no_such_output",
			}},
			upstreams:       upstreams,
			wantSentinel:    ErrInvalidDependencyDeclarations,
			wantMsgContains: "no_such_output",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, mods, deps := newDepsTestService(t)

			res, err := svc.RegisterModule(context.Background(), RegisterModuleInput{
				GitSource:       "git@example.com:stub.git",
				Version:         "v1.0.0",
				Name:            tt.selfName,
				OwnerTeamID:     1,
				Dependencies:    tt.deps,
				UpstreamOutputs: tt.upstreams,
			})

			if tt.wantSentinel != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantSentinel,
					"rejection must be identifiable via errors.Is")
				assert.Contains(t, err.Error(), tt.wantMsgContains,
					"rejection must carry the readable reason")
				assert.Nil(t, res)
				assert.Zero(t, mods.regCalls, "invalid declarations must fail before module persistence")
				assert.Empty(t, deps.created, "invalid declarations must not persist any dependency row")
				return
			}

			require.NoError(t, err)
			require.NotNil(t, res)
			assert.Equal(t, tt.wantDeps, len(deps.created), "valid declarations must persist their dependency rows")
			require.Len(t, deps.created, tt.wantDeps)
			if tt.wantDeps > 0 {
				d := deps.created[0]
				assert.Equal(t, "vpc_id", d.VariableName)
				assert.Equal(t, "vpc", d.DependsOnModule)
				assert.Equal(t, "vpc_id", d.OutputKey)
				assert.True(t, d.Required)
				assert.Equal(t, res.ModuleVersionID, d.ModuleVersionID,
					"dependency row must link to the freshly created version")
			}
		})
	}
}

// TestRegistryService_RegisterModule_DuplicateVersionKeepsSentinel pins the
// sentinel chain for the same-version-conflict path: the friendly Chinese
// copy must wrap (not replace) repo.ErrModuleVersionAlreadyRegistered so the
// Connect layer can map it to conflict semantics via errors.Is.
func TestRegistryService_RegisterModule_DuplicateVersionKeepsSentinel(t *testing.T) {
	svc, mods, _ := newDepsTestService(t)
	mods.regErr = repo.ErrModuleVersionAlreadyRegistered

	_, err := svc.RegisterModule(context.Background(), RegisterModuleInput{
		GitSource:   "git@example.com:stub.git",
		Version:     "v1.0.0",
		Name:        "rds",
		OwnerTeamID: 1,
	})

	require.Error(t, err)
	assert.ErrorIs(t, err, repo.ErrModuleVersionAlreadyRegistered,
		"same-version conflict must keep the sentinel chain (errors.Is)")
	assert.Contains(t, err.Error(), "已注册", "user-facing message keeps the Chinese copy")
	assert.Contains(t, err.Error(), "rds@v1.0.0")
}
