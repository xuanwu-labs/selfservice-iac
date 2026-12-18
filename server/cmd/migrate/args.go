package main

import "flag"

// defaultConfigPath is where aether-migrate reads its config when no
// -config flag is given. The Makefile targets run it from server/.
const defaultConfigPath = "config.yaml"

// splitFlags reads the config flag and returns the arguments cobra should
// run. The flag has to precede the command: everything after it is handed to
// cobra verbatim, and cobra knows nothing about -config. Parsing the flag
// from os.Args and then letting cobra re-parse the same slice made
// `migrate -config config.yaml up` fail with "unknown command config.yaml".
func splitFlags(args []string) (configPath string, rest []string, err error) {
	fs := flag.NewFlagSet("aether-migrate", flag.ContinueOnError)
	fs.StringVar(&configPath, "config", defaultConfigPath, "config file path")
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	return configPath, fs.Args(), nil
}
