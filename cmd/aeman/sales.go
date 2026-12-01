package main

import (
	"strings"

	"github.com/aenix-io/aeman/internal/server"
)

// salesConfig assembles the sales module's settings: the repository and the
// host name from flags, the secrets from the environment only (kept out of
// flags so they stay out of `ps`). No repository, no module.
func salesConfig(repo, host string, env func(string) string) *server.SalesConfig {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return nil
	}
	return &server.SalesConfig{
		RepoURL:         repo,
		Token:           env("AEMAN_SALES_GIT_TOKEN"),
		PipedriveToken:  env("AEMAN_PIPEDRIVE_TOKEN"),
		PipedriveDomain: env("AEMAN_PIPEDRIVE_DOMAIN"),
		// Any value but empty, "0" or "false" keeps Pipedrive to reading.
		PipedriveReadOnly: readOnlyFlag(env("AEMAN_PIPEDRIVE_READONLY")),
		Host:              strings.TrimSpace(host),
	}
}

// readOnlyFlag reads a yes/no environment value.
func readOnlyFlag(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v != "" && v != "0" && v != "false" && v != "no"
}
