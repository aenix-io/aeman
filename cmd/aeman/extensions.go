package main

import "github.com/aenix-io/aeman/internal/server"

// extensionsConfig reads the extensions contract's variables
// (docs/design/extensions.md). They are environment-only, like the OAuth
// client secret, so the HMAC key never shows in `ps`. No AEMAN_EXTENSIONS is
// no extensions, and the server behaves as it always has.
func extensionsConfig(env func(string) string) (*server.ExtensionsConfig, error) {
	return server.ParseExtensions(server.ExtensionsEnv{
		List:    env("AEMAN_EXTENSIONS"),
		Secret:  env("AEMAN_EXTENSION_SECRET"),
		Hosts:   env("AEMAN_EXTENSION_HOSTS"),
		Tokens:  env("AEMAN_EXTENSION_TOKENS"),
		BaseURL: env("AEMAN_BASE_URL"),
	})
}
