package connect

// Tests for the registry error-mapping seam: a %w-wrapped RegisterModule
// failure must map to conflict semantics on the duplicate-version sentinel,
// SCHEMA_INVALID on invalid dependency declarations, and INTERNAL for
// everything else. Also pins that ListGitRefs failures never leak local
// machine detail (temp clone paths, git stderr) into the client message.

import (
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
)

// friendlyDuplicate mirrors the service-side wrapping: the Chinese copy stays
// the primary user-facing text, with the sentinel preserved via %w.
func friendlyDuplicate(err error) error {
	return fmt.Errorf("registry: 模块 rds-mysql@v1.0.0 已注册（同一 Git 源）。如需更新代码，请先在 Git 仓库打新 tag 或换分支再注册: %w", err)
}

func TestMapRegisterModuleError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantReason string
		wantCode   connect.Code
		wantMsg    string
	}{
		{
			name:       "duplicate version maps to conflict semantics",
			err:        friendlyDuplicate(repo.ErrModuleVersionAlreadyRegistered),
			wantReason: "STATE_CONFLICT",
			wantCode:   connect.CodeAlreadyExists,
			wantMsg:    "已注册",
		},
		{
			name:       "duplicate version sentinel survives double wrapping",
			err:        fmt.Errorf("outer context: %w", friendlyDuplicate(repo.ErrModuleVersionAlreadyRegistered)),
			wantReason: "STATE_CONFLICT",
			wantCode:   connect.CodeAlreadyExists,
		},
		{
			name:       "invalid dependency declarations map to schema invalid",
			err:        fmt.Errorf("registry: %w: 变量 \"nope\" 不在本模块契约中", registry.ErrInvalidDependencyDeclarations),
			wantReason: "SCHEMA_INVALID",
			wantCode:   connect.CodeInvalidArgument,
			wantMsg:    "不在本模块契约中",
		},
		{
			name:       "unknown error maps to internal",
			err:        errors.New("registry: clone git@example.com:stub.git@v1: connection refused"),
			wantReason: "INTERNAL_ERROR",
			wantCode:   connect.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapRegisterModuleError(tt.err)
			require.Error(t, got)

			reason, ok := platformerrors.CodeOf(got)
			require.True(t, ok, "must be a structured platform error with an ErrorInfo reason")
			assert.Equal(t, tt.wantReason, reason)

			code, ok := platformerrors.GRPCCodeOf(got)
			require.True(t, ok)
			assert.Equal(t, tt.wantCode, code)

			if tt.wantMsg != "" {
				assert.Contains(t, got.Error(), tt.wantMsg,
					"client message must keep the wrapped user-facing copy")
			}
		})
	}
}

func TestGitRefsFailureMessageHidesLocalDetail(t *testing.T) {
	raw := errors.New(`registry: list refs: exit status 128: fatal: unable to access ` +
		`'C:\Users\alice\AppData\Local\Temp\aether-register-123456\': Failed to connect`)
	msg := gitRefsFailureMessage(raw)

	assert.NotEmpty(t, msg, "client still gets a generic actionable message")
	assert.NotContains(t, msg, raw.Error(), "raw git error must not reach the client")
	assert.NotContains(t, msg, "C:\\")
	assert.NotContains(t, msg, "alice")
	assert.NotContains(t, msg, "Temp")
}
