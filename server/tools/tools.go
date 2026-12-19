//go:build tools

// Package tools pins code-generation commands as module dependencies so the
// versions are reproducible from source control alone (no global installs,
// nothing on PATH). The blank imports live behind the "tools" build tag so
// this file never compiles into the server binaries; go.mod records them.
//
// Build (or run) the tools through the make targets, e.g. `make wire-gen`,
// which runs the equivalent of:
//
//	cd tools && go build -o ../bin/ github.com/google/wire/cmd/wire
//	cd .. && ./bin/wire gen ./cmd/...
//
// The wire command is pinned to v0.6.0 with golang.org/x/tools v0.24.1: the
// versions wire v0.6.0 declared in its own go.mod no longer compile under
// current Go toolchains (invalid array length in x/tools v0.17.0), so this
// module overrides them with a combination verified to build.
package tools

import (
	_ "github.com/google/wire/cmd/wire"
)
