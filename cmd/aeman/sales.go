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
		Host:            strings.TrimSpace(host),
	}
}
