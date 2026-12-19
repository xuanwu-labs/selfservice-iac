package connect

// registry_errors.go centralizes the RegistryAdminService error mapping:
// raw (possibly %w-wrapped) core/registry failures → structured platform
// errors. Keeping it in pure functions makes the mapping table-testable
// without any handler/database scaffolding.

import (
	"errors"

	"connectrpc.com/connect"

	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/data/repo"
	platformerrors "github.com/xuanwu-labs/selfservice-iac/server/internal/errors"
	commonv1 "github.com/xuanwu-labs/selfservice-iac/server/internal/proto/platform/v1/common"
)

// mapRegisterModuleError maps a RegisterModule failure to its Connect error.
// The service wraps causes with %w, so the sentinel chain decides the
// business code:
//   - repo.ErrModuleVersionAlreadyRegistered → STATE_CONFLICT /
//     AlreadyExists: a user-input conflict (re-registering the same version),
//     not a server fault — it must not surface as a 500.
//   - registry.ErrInvalidDependencyDeclarations → SCHEMA_INVALID /
//     InvalidArgument: the operator submitted declarations that fail
//     validation.
//   - anything else → INTERNAL_ERROR / Internal.
//
// The client-visible message keeps the wrapped (Chinese) copy from the
// service unchanged.
func mapRegisterModuleError(err error) error {
	switch {
	case errors.Is(err, repo.ErrModuleVersionAlreadyRegistered):
		return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_STATE_CONFLICT, connect.CodeAlreadyExists,
			"register module: %v", err)
	case errors.Is(err, registry.ErrInvalidDependencyDeclarations):
		return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_SCHEMA_INVALID, connect.CodeInvalidArgument,
			"register module: %v", err)
	default:
		return platformerrors.New(commonv1.ErrorCode_ERROR_CODE_INTERNAL_ERROR, connect.CodeInternal,
			"register module: %v", err)
	}
}

// gitRefsFailureMessage returns the client-safe message for a ListGitRefs
// failure. Git/ls-remote errors embed local machine detail (temp clone dirs,
// stderr output); the raw error is logged server-side instead and never
// interpolated into the response.
func gitRefsFailureMessage(err error) string {
	_ = err // deliberately unused: the detail must not reach the client
	return "获取 Git 分支/标签失败：请检查仓库地址与访问凭据"
}
