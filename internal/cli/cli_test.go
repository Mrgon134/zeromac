package cli

import (
	"os"
	"strings"
	"testing"
)

func TestVersionAndHelp(t *testing.T) {
	r := runCLI("", "--version")
	if r.code != 0 || strings.TrimSpace(r.stdout) != "zeromac "+Version {
		t.Fatalf("version: %d %q", r.code, r.stdout)
	}
	r = runCLI("", "-v", "--json")
	if m := decodeJSON(t, r.stdout); m["version"] != Version {
		t.Fatalf("json version: %s", r.stdout)
	}
	r = runCLI("", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "signing setup") || !strings.Contains(r.stdout, "parse-log") {
		t.Fatalf("help: %d %s", r.code, r.stdout)
	}
	r = runCLI("", "help", "ship")
	if !strings.Contains(r.stdout, "--wait-processing") {
		t.Fatalf("ship help: %s", r.stdout)
	}
	r = runCLI("", "bogus")
	if r.code != 2 {
		t.Fatalf("unknown command exit = %d", r.code)
	}
	r = runCLI("", "--json", "bogus")
	if r.code != 2 || decodeJSON(t, r.stdout)["ok"] != false {
		t.Fatalf("json error: %d %s", r.code, r.stdout)
	}
}

func TestInitCLI(t *testing.T) {
	dir := t.TempDir()
	r := runCLI("", "init", "Cool", "--dir", dir, "--json", "--min-ios", "16.4")
	if r.code != 0 {
		t.Fatalf("init: %s %s", r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	if m["ok"] != true || m["bundle_id"] != "com.example.cool" || m["command"] != "init" {
		t.Fatalf("init json: %s", r.stdout)
	}
	if files, _ := m["files"].([]any); len(files) != 10 {
		t.Fatalf("files = %v", m["files"])
	}
	r = runCLI("", "--dir", dir, "init", "Cool")
	if r.code == 0 || !strings.Contains(r.stderr, "--force") {
		t.Fatalf("expected force protection, got %d %s", r.code, r.stderr)
	}
	r = runCLI("", "--dir", dir, "init", "Cool", "--force")
	if r.code != 0 {
		t.Fatalf("force init: %s", r.stderr)
	}
	r = runCLI("", "--dir", t.TempDir(), "init")
	if r.code != 2 {
		t.Fatalf("missing name exit = %d", r.code)
	}
}

func TestDoctorJSONSchema(t *testing.T) {
	dir := initProject(t)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("PATH", t.TempDir()) // hide git and gh
	t.Setenv("ASC_KEY_ID", "")
	t.Setenv("ASC_ISSUER_ID", "")
	t.Setenv("ASC_KEY_P8_PATH", "")
	r := runCLI("", "--json", "--dir", dir, "doctor")
	if r.code != 1 {
		t.Fatalf("doctor exit = %d: %s", r.code, r.stdout)
	}
	m := decodeJSON(t, r.stdout)
	for _, k := range []string{"ok", "command", "checks", "summary"} {
		if _, ok := m[k]; !ok {
			t.Errorf("doctor JSON missing %q", k)
		}
	}
	checks, _ := m["checks"].([]any)
	if len(checks) < 6 {
		t.Fatalf("checks = %d", len(checks))
	}
	names := map[string]string{}
	for _, c := range checks {
		cm := c.(map[string]any)
		for _, k := range []string{"name", "status", "detail"} {
			if _, ok := cm[k]; !ok {
				t.Errorf("check missing %q: %v", k, cm)
			}
		}
		st := cm["status"].(string)
		if st != "pass" && st != "warn" && st != "fail" {
			t.Errorf("bad status %q", st)
		}
		names[cm["name"].(string)] = st
	}
	if names["zeromac.yml"] != "pass" || names["project.yml"] != "pass" || names["workflow"] != "pass" {
		t.Fatalf("project checks: %v", names)
	}
	if names["git"] != "fail" || names["github auth"] != "fail" {
		t.Fatalf("expected git/auth failures: %v", names)
	}
	if m["ok"] != false {
		t.Fatal("ok should be false")
	}
}

func TestParseLogCLI(t *testing.T) {
	f := projectPath(t.TempDir(), "build.log")
	_ = os.WriteFile(f, []byte("Sources/A.swift:3:1: error: bad\nSources/A.swift:3:1: error: bad\n"), 0o644)
	r := runCLI("", "--json", "parse-log", f)
	m := decodeJSON(t, r.stdout)
	if r.code != 0 || m["errors"].(float64) != 1 {
		t.Fatalf("parse-log: %d %s", r.code, r.stdout)
	}
	r = runCLI("Sources/B.swift:4:2: warning: w\n", "parse-log", "-")
	if !strings.Contains(r.stdout, "Sources/B.swift:4:2: warning: w") {
		t.Fatalf("stdin parse: %s", r.stdout)
	}
}
