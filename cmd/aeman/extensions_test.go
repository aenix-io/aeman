package main

import "testing"

// The four variables of the extensions contract are read from the
// environment (the secret stays out of `ps`), and the base URL the host
// redirect needs is the sign-in's own AEMAN_BASE_URL.
func TestExtensionsAreReadFromTheEnvironment(t *testing.T) {
	env := map[string]string{
		"AEMAN_EXTENSIONS":       "sales=http://aeman-sales:8080",
		"AEMAN_EXTENSION_SECRET": "0123456789abcdef0123456789abcdef",
		"AEMAN_EXTENSION_HOSTS":  "sales.aeman.example.com=sales",
		"AEMAN_EXTENSION_TOKENS": "sales",
		"AEMAN_BASE_URL":         "https://aeman.example.com",
	}
	cfg, err := extensionsConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Extensions) != 1 || !cfg.Extensions[0].ForgeToken || cfg.Hosts["sales.aeman.example.com"] != "sales" || cfg.BaseURL != "https://aeman.example.com" {
		t.Fatalf("config = %+v", cfg)
	}
	if cfg, err := extensionsConfig(func(string) string { return "" }); cfg != nil || err != nil {
		t.Fatalf("no variables = (%v, %v), want nothing configured", cfg, err)
	}
	delete(env, "AEMAN_EXTENSION_SECRET")
	if _, err := extensionsConfig(func(k string) string { return env[k] }); err == nil {
		t.Fatal("extensions without a secret were accepted")
	}
}
