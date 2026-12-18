package main

import (
	"flag"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSplitFlags pins how aether-migrate reads its arguments: the config
// flag is parsed by the standard library and must come before the command;
// everything after it is handed to cobra verbatim. Parsing it the old way
// (flag.Parse, then cobra on os.Args) made the Makefile's
// `migrate -config config.yaml up` fail with "unknown command config.yaml".
func TestSplitFlags(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantConfig string
		wantRest   []string
	}{
		{
			name:       "config flag before the command (the Makefile form)",
			args:       []string{"-config", "custom.yaml", "up"},
			wantConfig: "custom.yaml",
			wantRest:   []string{"up"},
		},
		{
			name:       "config flag in equals form",
			args:       []string{"--config=custom.yaml", "status"},
			wantConfig: "custom.yaml",
			wantRest:   []string{"status"},
		},
		{
			name:       "no flags",
			args:       []string{"status"},
			wantConfig: "config.yaml",
			wantRest:   []string{"status"},
		},
		{
			name:       "config flag after the command is left for cobra to reject",
			args:       []string{"status", "-config", "custom.yaml"},
			wantConfig: "config.yaml",
			wantRest:   []string{"status", "-config", "custom.yaml"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath, rest, err := splitFlags(tc.args)
			require.NoError(t, err)
			assert.Equal(t, tc.wantConfig, configPath)
			assert.Equal(t, tc.wantRest, rest)
		})
	}

	t.Run("help flag is reported as flag.ErrHelp", func(t *testing.T) {
		_, _, err := splitFlags([]string{"-h"})
		assert.ErrorIs(t, err, flag.ErrHelp)
	})

	t.Run("unknown flag is an error", func(t *testing.T) {
		_, _, err := splitFlags([]string{"-nope", "up"})
		assert.Error(t, err)
	})
}
