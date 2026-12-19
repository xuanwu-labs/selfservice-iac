package codegen_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/xuanwu-labs/selfservice-iac/server/core/codegen"
	"github.com/xuanwu-labs/selfservice-iac/server/core/registry"
	"github.com/xuanwu-labs/selfservice-iac/server/core/stackmodel/pathgenerator"
)

// TestGenerate_S3EndpointUsesEndpointsMap pins how a self-managed S3 backend
// (MinIO) is addressed. Terraform deprecated the `endpoint` argument of the
// s3 backend in favour of the `endpoints` map; every plan and destroy against
// the dev backend printed the deprecation warning.
func TestGenerate_S3EndpointUsesEndpointsMap(t *testing.T) {
	fs, err := newGenerator().Generate(context.Background(), codegen.CodegenInput{
		Meta:          pathgenerator.StackMeta{Layer: "application", Tenant: "platform-default", Team: "platform-ops", Component: "ecs", Env: "dev"},
		PathTemplate:  tmplApplication,
		Contract:      &registry.Contract{},
		Defaults:      map[string]any{},
		FormValues:    map[string]any{},
		Governance:    map[string]any{},
		Cardinality:   "single",
		ModuleSource:  "git::http://example.invalid/modules.git//atomic/ecs?ref=abc123",
		ComponentName: "ecs",
		Backend:       codegen.BackendConfig{Kind: "s3", Bucket: "tm-state", Region: "us-east-1", Endpoint: "http://minio.example.com:9000"},
		Dependencies: []codegen.DependencyRef{
			{Alias: "vpc", StateKey: "global/vpc-platform-default-dev"},
		},
	})
	require.NoError(t, err)

	cases := []struct {
		name string
		path string
	}{
		{name: "stack backend block", path: "application/platform-default/platform-ops/ecs-dev/backend.tf"},
		{name: "cross-layer remote state data source", path: "application/platform-default/platform-ops/ecs-dev/cross-layer.tf"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := string(fs[tc.path])
			require.NotEmpty(t, body, "expected %s to be generated", tc.path)
			assert.Contains(t, body, `endpoints = {`)
			assert.Contains(t, body, `s3 = "http://minio.example.com:9000"`)
			assert.NotContains(t, body, `endpoint `)
			assert.NotContains(t, body, `endpoint=`)
		})
	}
}
