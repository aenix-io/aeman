package main

import "testing"

func TestSalesConfigIsOffWithoutARepository(t *testing.T) {
	env := func(k string) string { return map[string]string{"AEMAN_PIPEDRIVE_TOKEN": "pd"}[k] }
	if salesConfig("  ", "sales.example.com", env) != nil {
		t.Fatal("a Pipedrive token or a host alone must not switch the module on")
	}
	cfg := salesConfig("https://github.com/acme/sales.git", " sales.example.com ", env)
	if cfg == nil || cfg.PipedriveToken != "pd" || cfg.Host != "sales.example.com" || cfg.Token != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
}

func TestPipedriveReadOnlyFlag(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "no": false, "1": true, "true": true, "yes": true} {
		if got := readOnlyFlag(v); got != want {
			t.Errorf("readOnlyFlag(%q) = %v", v, got)
		}
	}
}
