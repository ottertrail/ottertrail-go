package main

import (
	"bytes"
	"os"
	"testing"
)

// api.go is what apigen makes of testdata/openapi.json now.
func TestAPIGoIsCurrent(t *testing.T) {
	spec, err := os.ReadFile("../../testdata/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := Generate(spec)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../api.go")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("api.go is not current: run go generate ./... in the module's root")
	}
}

func TestGoName(t *testing.T) {
	for name, want := range map[string]string{
		"list_projects": "ListProjects", "ping_url": "PingURL", "error": "Error",
		"projectId": "ProjectID", "fingerprint": "Fingerprint", "web_analytics_list": "WebAnalyticsList",
	} {
		if got := GoName(name); got != want {
			t.Errorf("GoName(%q) = %q, want %q", name, got, want)
		}
	}
}
