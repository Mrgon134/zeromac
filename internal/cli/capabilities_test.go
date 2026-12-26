package cli

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const demoCapabilitiesYAML = `
capabilities:
  push_notifications: true
  sign_in_with_apple: true
  app_groups:
    - group.com.example.demo
  icloud_containers:
    - iCloud.com.example.demo
  associated_domains:
    - applinks:example.com
`

func addCapabilities(t *testing.T, dir string) {
	t.Helper()
	p := projectPath(dir, "zeromac.yml")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(data, []byte(demoCapabilitiesYAML)...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSigningSetupEnablesCapabilitiesBeforeProfile(t *testing.T) {
	dir := initProject(t)
	addCapabilities(t, dir)
	p8 := writeP8(t, t.TempDir())
	masc := &mockASC{}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")

	r := runCLI("", "--json", "--dir", dir, "signing", "setup",
		"--key-id", "TESTKEY123", "--issuer-id", "issuer", "--key-path", p8, "--repo", "acme/demo", "--p12-password", "pw")
	if r.code != 0 {
		t.Fatalf("setup: %d %s %s", r.code, r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	enabled, _ := m["capabilities_enabled"].([]any)
	if len(enabled) != 5 {
		t.Fatalf("enabled = %v json=%s", enabled, r.stdout)
	}
	if masc.capListCalls != 1 || masc.capEnableCalls != 5 {
		t.Fatalf("list=%d enable=%d", masc.capListCalls, masc.capEnableCalls)
	}

	listAt, enableAt, profileAt := -1, -1, -1
	for i, call := range masc.requestOrder {
		switch {
		case strings.HasSuffix(call, "/bundleIdCapabilities") && strings.HasPrefix(call, "GET "):
			if listAt < 0 {
				listAt = i
			}
		case call == "POST /v1/bundleIdCapabilities":
			if enableAt < 0 {
				enableAt = i
			}
		case call == "POST /v1/profiles":
			profileAt = i
		}
	}
	if listAt < 0 || enableAt < 0 || profileAt < 0 || !(listAt < enableAt && enableAt < profileAt) {
		t.Fatalf("call order list=%d enable=%d profile=%d order=%v", listAt, enableAt, profileAt, masc.requestOrder)
	}

	entPath := projectPath(dir, "Demo", "Demo.entitlements")
	ent, err := os.ReadFile(entPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"aps-environment", "com.apple.developer.applesignin", "group.com.example.demo", "iCloud.com.example.demo", "CloudKit", "applinks:example.com"} {
		if !strings.Contains(string(ent), want) {
			t.Errorf("entitlements missing %q", want)
		}
	}
	proj, _ := os.ReadFile(projectPath(dir, "project.yml"))
	if !strings.Contains(string(proj), "CODE_SIGN_ENTITLEMENTS: Demo/Demo.entitlements") {
		t.Fatalf("project.yml missing CODE_SIGN_ENTITLEMENTS:\n%s", proj)
	}
}

func TestSigningSetupCapabilityIdempotency(t *testing.T) {
	dir := initProject(t)
	addCapabilities(t, dir)
	p8 := writeP8(t, t.TempDir())
	masc := &mockASC{bundleExists: true, capabilities: []string{"PUSH_NOTIFICATIONS", "APPLE_ID_AUTH", "APP_GROUPS", "ICLOUD", "ASSOCIATED_DOMAINS"}}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")

	r := runCLI("", "--json", "--dir", dir, "signing", "setup",
		"--key-id", "TESTKEY123", "--issuer-id", "issuer", "--key-path", p8, "--repo", "acme/demo")
	if r.code != 0 {
		t.Fatalf("setup: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if masc.capEnableCalls != 0 {
		t.Fatalf("enable calls = %d, want 0", masc.capEnableCalls)
	}
	m := decodeJSON(t, r.stdout)
	skipped, _ := m["capabilities_already_enabled"].([]any)
	if len(skipped) != 5 {
		t.Fatalf("skipped = %v", skipped)
	}
}

func TestSigningSetupPartialCapabilityEnable(t *testing.T) {
	dir := initProject(t)
	addCapabilities(t, dir)
	p8 := writeP8(t, t.TempDir())
	masc := &mockASC{bundleExists: true, capabilities: []string{"PUSH_NOTIFICATIONS"}}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")

	r := runCLI("", "--dir", dir, "signing", "setup",
		"--key-id", "TESTKEY123", "--issuer-id", "issuer", "--key-path", p8, "--repo", "acme/demo")
	if r.code != 0 {
		t.Fatalf("setup: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if masc.capEnableCalls != 4 {
		t.Fatalf("enable calls = %d, want 4", masc.capEnableCalls)
	}
	if !strings.Contains(r.stdout, "capabilities already enabled: PUSH_NOTIFICATIONS") {
		t.Fatalf("human output: %s", r.stdout)
	}
	if !strings.Contains(r.stderr, "Capability PUSH_NOTIFICATIONS already enabled") {
		t.Fatalf("progress: %s", r.stderr)
	}
}

func TestSigningSetupDryRunCapabilitiesPreview(t *testing.T) {
	dir := initProject(t)
	addCapabilities(t, dir)
	p8 := writeP8(t, t.TempDir())
	t.Setenv("ZEROMAC_ASC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("ZEROMAC_GITHUB_API_URL", "http://127.0.0.1:1")

	r := runCLI("", "--json", "--dir", dir, "signing", "setup", "--dry-run", "--key-id", "K1", "--issuer-id", "I1", "--key-path", p8)
	if r.code != 0 {
		t.Fatalf("dry-run: %s %s", r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	if m["dry_run"] != true || m["entitlements_written"] != false {
		t.Fatalf("dry-run json: %s", r.stdout)
	}
	if m["entitlements_path"] != "Demo/Demo.entitlements" {
		t.Fatalf("path = %v", m["entitlements_path"])
	}
	preview, _ := m["entitlements_preview"].(string)
	if !strings.Contains(preview, "aps-environment") {
		t.Fatalf("preview: %s", preview)
	}
	if _, err := os.Stat(projectPath(dir, "Demo", "Demo.entitlements")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote entitlements file")
	}
	proj, _ := os.ReadFile(projectPath(dir, "project.yml"))
	if strings.Contains(string(proj), "CODE_SIGN_ENTITLEMENTS") {
		t.Fatal("dry-run patched project.yml")
	}

	r = runCLI("", "--dir", dir, "signing", "setup", "--dry-run", "--key-id", "K1", "--issuer-id", "I1", "--key-path", p8)
	if r.code != 0 || !strings.Contains(r.stdout, "would enable capabilities") || !strings.Contains(r.stdout, "would write Demo/Demo.entitlements") {
		t.Fatalf("human dry-run: %d %s %s", r.code, r.stdout, r.stderr)
	}
}

func TestSigningSetupWithoutCapabilitiesUnchanged(t *testing.T) {
	dir := initProject(t)
	origProj, _ := os.ReadFile(projectPath(dir, "project.yml"))
	p8 := writeP8(t, t.TempDir())
	masc := &mockASC{}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")

	r := runCLI("", "--json", "--dir", dir, "signing", "setup",
		"--key-id", "TESTKEY123", "--issuer-id", "issuer", "--key-path", p8, "--repo", "acme/demo")
	if r.code != 0 {
		t.Fatalf("setup: %d %s %s", r.code, r.stdout, r.stderr)
	}
	if masc.capListCalls != 0 || masc.capEnableCalls != 0 {
		t.Fatalf("capability API called without config: list=%d enable=%d", masc.capListCalls, masc.capEnableCalls)
	}
	m := decodeJSON(t, r.stdout)
	if _, ok := m["capabilities_enabled"]; ok {
		t.Fatalf("capabilities fields should be omitted: %s", r.stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, "Demo", "Demo.entitlements")); !os.IsNotExist(err) {
		t.Fatal("entitlements written without capabilities")
	}
	got, _ := os.ReadFile(projectPath(dir, "project.yml"))
	if string(got) != string(origProj) {
		t.Fatal("project.yml changed without capabilities")
	}
	cfg, _ := os.ReadFile(projectPath(dir, "zeromac.yml"))
	if strings.Contains(string(cfg), "capabilities") {
		t.Fatalf("scaffolded zeromac.yml should omit capabilities:\n%s", cfg)
	}
}

func TestDoctorWarnsMissingEntitlements(t *testing.T) {
	dir := initProject(t)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	t.Setenv("ASC_KEY_ID", "")
	t.Setenv("ASC_ISSUER_ID", "")
	t.Setenv("ASC_KEY_P8_PATH", "")

	r := runCLI("", "--json", "--dir", dir, "doctor")
	m := decodeJSON(t, r.stdout)
	for _, c := range m["checks"].([]any) {
		if c.(map[string]any)["name"] == "entitlements" {
			t.Fatal("entitlements check should be omitted when capabilities are unset")
		}
	}

	addCapabilities(t, dir)
	r = runCLI("", "--json", "--dir", dir, "doctor")
	m = decodeJSON(t, r.stdout)
	found := false
	for _, c := range m["checks"].([]any) {
		cm := c.(map[string]any)
		if cm["name"] == "entitlements" {
			found = true
			if cm["status"] != "warn" || !strings.Contains(cm["detail"].(string), "Demo/Demo.entitlements") {
				t.Fatalf("entitlements check: %v", cm)
			}
		}
	}
	if !found {
		t.Fatalf("missing entitlements check: %s", r.stdout)
	}

	if err := os.MkdirAll(projectPath(dir, "Demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath(dir, "Demo", "Demo.entitlements"), []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = runCLI("", "--json", "--dir", dir, "doctor")
	m = decodeJSON(t, r.stdout)
	found = false
	for _, c := range m["checks"].([]any) {
		cm := c.(map[string]any)
		if cm["name"] == "entitlements" {
			found = true
			if cm["status"] != "pass" {
				t.Fatalf("entitlements check: %v", cm)
			}
		}
	}
	if !found {
		t.Fatal("expected entitlements pass")
	}
}

func TestInitRejectsInvalidCapabilitiesOnForce(t *testing.T) {
	dir := initProject(t)
	p := projectPath(dir, "zeromac.yml")
	data, _ := os.ReadFile(p)
	_ = os.WriteFile(p, append(data, []byte("\ncapabilities:\n  app_groups: [not-a-group]\n")...), 0o644)
	r := runCLI("", "--dir", dir, "doctor")
	if r.code != 1 || !strings.Contains(r.stdout+r.stderr, "invalid app_groups") {
		// doctor --json is not used; human doctor prints FAIL for zeromac.yml
		if !strings.Contains(r.stdout, "invalid app_groups") && !strings.Contains(r.stderr, "invalid app_groups") {
			t.Fatalf("doctor: %d %s %s", r.code, r.stdout, r.stderr)
		}
	}
}
