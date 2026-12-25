package cli

import (
	"encoding/base64"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Mrgon134/zeromac/internal/signing"
)

func TestSigningSetupEndToEnd(t *testing.T) {
	for _, bundleExists := range []bool{false, true} {
		dir := initProject(t)
		p8 := writeP8(t, t.TempDir())
		masc := &mockASC{bundleExists: bundleExists}
		ascSrv := httptest.NewServer(masc.handler(t))
		defer ascSrv.Close()
		mgh := newMockGH("success")
		ghSrv := httptest.NewServer(mgh.handler(t))
		defer ghSrv.Close()

		t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
		t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
		t.Setenv("GITHUB_TOKEN", "test-token")
		t.Setenv("GH_TOKEN", "")

		r := runCLI("", "--json", "--dir", dir, "signing", "setup",
			"--key-id", "TESTKEY123", "--issuer-id", "69a6de00-0000-0000-0000-000000000000",
			"--key-path", p8, "--repo", "acme/demo", "--p12-password", "pw-123")
		if r.code != 0 {
			t.Fatalf("signing setup (bundleExists=%v): %d\n%s\n%s", bundleExists, r.code, r.stdout, r.stderr)
		}
		m := decodeJSON(t, r.stdout)
		if m["ok"] != true || m["bundle_id_created"] == bundleExists {
			t.Fatalf("result: %s", r.stdout)
		}
		if masc.createdBundle == bundleExists {
			t.Fatalf("bundle create called=%v, existed=%v", masc.createdBundle, bundleExists)
		}

		data := masc.profileBody["data"].(map[string]any)
		attrs := data["attributes"].(map[string]any)
		if attrs["profileType"] != "IOS_APP_STORE" {
			t.Fatalf("profileType = %v", attrs["profileType"])
		}
		rels := data["relationships"].(map[string]any)
		if rels["bundleId"].(map[string]any)["data"].(map[string]any)["id"] != "BID1" {
			t.Fatalf("profile bundle relationship: %v", rels)
		}
		certs := rels["certificates"].(map[string]any)["data"].([]any)
		if certs[0].(map[string]any)["id"] != "CERT1" {
			t.Fatalf("profile cert relationship: %v", certs)
		}

		if len(mgh.secrets) != 6 {
			t.Fatalf("secrets = %v", keys(mgh.secrets))
		}
		p8data, _ := os.ReadFile(p8)
		if mgh.secrets["ASC_KEY_P8"] != string(p8data) || mgh.secrets["ASC_KEY_ID"] != "TESTKEY123" || mgh.secrets["ASC_ISSUER_ID"] != "69a6de00-0000-0000-0000-000000000000" {
			t.Fatal("ASC secrets mismatch")
		}
		if mgh.secrets["IOS_DIST_P12_PASSWORD"] != "pw-123" {
			t.Fatal("p12 password secret mismatch")
		}
		p12, err := base64.StdEncoding.DecodeString(mgh.secrets["IOS_DIST_P12_BASE64"])
		if err != nil {
			t.Fatal(err)
		}
		key, cert, err := signing.DecodeP12(p12, "pw-123")
		if err != nil {
			t.Fatalf("decode uploaded p12: %v", err)
		}
		if string(cert.Raw) != string(masc.certDER) {
			t.Fatal("p12 certificate differs from issued certificate")
		}
		localKey, err := signing.ParseRSAPrivateKeyPEM(mustRead(t, projectPath(dir, ".zeromac", "signing", "distribution.key.pem")))
		if err != nil || localKey.D.Cmp(key.D) != 0 {
			t.Fatalf("p12 key differs from local key: %v", err)
		}
		prof, _ := base64.StdEncoding.DecodeString(mgh.secrets["IOS_PROVISION_PROFILE_BASE64"])
		if string(prof) != string(masc.profileBytes) {
			t.Fatal("profile secret mismatch")
		}
		if strings.Contains(r.stdout, "pw-123") || strings.Contains(r.stdout, "PRIVATE KEY") {
			t.Fatal("secret material leaked to output")
		}

		d := runCLI("", "--json", "--dir", dir, "doctor", "--repo", "acme/demo")
		dm := decodeJSON(t, d.stdout)
		found := false
		for _, c := range dm["checks"].([]any) {
			cm := c.(map[string]any)
			if cm["name"] == "github secrets" && cm["status"] == "pass" {
				found = true
			}
		}
		if !found {
			t.Fatalf("doctor did not report secrets present: %s", d.stdout)
		}
	}
}

func TestSigningSetupDryRunMakesNoRemoteCalls(t *testing.T) {
	dir := initProject(t)
	p8 := writeP8(t, t.TempDir())
	t.Setenv("ZEROMAC_ASC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("ZEROMAC_GITHUB_API_URL", "http://127.0.0.1:1")
	r := runCLI("", "--json", "--dir", dir, "signing", "setup", "--dry-run", "--key-id", "K1", "--issuer-id", "I1", "--key-path", p8)
	if r.code != 0 {
		t.Fatalf("dry-run: %s %s", r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	if m["dry_run"] != true || m["jwt_verified"] != true || m["rsa_key_bits"].(float64) != 2048 {
		t.Fatalf("dry-run json: %s", r.stdout)
	}
}

func TestSigningSetupMissingCredentials(t *testing.T) {
	dir := initProject(t)
	t.Setenv("ASC_KEY_ID", "")
	t.Setenv("ASC_ISSUER_ID", "")
	t.Setenv("ASC_KEY_P8_PATH", "")
	r := runCLI("", "--dir", dir, "signing", "setup")
	if r.code != 1 || !strings.Contains(r.stderr, "missing App Store Connect credentials") {
		t.Fatalf("got %d %s", r.code, r.stderr)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"remote", "add", "origin", "git@github.com:acme/demo.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

const failLog = "2026-12-25T06:00:02.000Z /Users/runner/work/demo/demo/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope\n** BUILD FAILED **\n"

func TestBuildSuccessAndFailure(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")

	r := runCLI("", "--json", "--dir", dir, "build", "--repo", "acme/demo", "--ref", "main")
	if r.code != 0 {
		t.Fatalf("build: %d %s %s", r.code, r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	if m["conclusion"] != "success" || m["run_id"].(float64) != 4242 {
		t.Fatalf("build json: %s", r.stdout)
	}
	in := mgh.dispatches[0]["inputs"].(map[string]any)
	if in["mode"] != "build" || mgh.dispatches[0]["ref"] != "main" {
		t.Fatalf("dispatch body: %v", mgh.dispatches[0])
	}

	mgh.conclusion = "failure"
	mgh.logs = failLog
	r = runCLI("", "--json", "--dir", dir, "build", "--repo", "acme/demo")
	if r.code != 1 {
		t.Fatalf("failed build exit = %d: %s", r.code, r.stdout)
	}
	m = decodeJSON(t, r.stdout)
	diags := m["diagnostics"].([]any)
	if len(diags) != 2 {
		t.Fatalf("diagnostics: %s", r.stdout)
	}
	d0 := diags[0].(map[string]any)
	if d0["line"].(float64) != 12 || d0["column"].(float64) != 9 || d0["severity"] != "error" {
		t.Fatalf("diag: %v", d0)
	}

	r = runCLI("", "--dir", dir, "build", "--repo", "acme/demo")
	if !strings.Contains(r.stdout, "Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope") {
		t.Fatalf("human diagnostics: %s", r.stdout)
	}
}

func TestBuildDispatchWithoutRunIDFallsBackToListing(t *testing.T) {
	dir := initProject(t)
	gitInit(t, dir)
	mgh := newMockGH("success")
	mgh.returnRunID = false
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")

	r := runCLI("", "--json", "--dir", dir, "build")
	if r.code != 0 {
		t.Fatalf("build: %d %s %s", r.code, r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	if m["repo"] != "acme/demo" || m["ref"] != "main" || m["run_id"].(float64) != 4242 {
		t.Fatalf("json: %s", r.stdout)
	}
}

func TestBuildNoWait(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	r := runCLI("", "--json", "--dir", dir, "build", "--repo", "acme/demo", "--no-wait")
	m := decodeJSON(t, r.stdout)
	if r.code != 0 || m["run_url"] == nil {
		t.Fatalf("no-wait: %d %s", r.code, r.stdout)
	}
}

func TestShipReportsTestFlightState(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	masc := &mockASC{builds: []map[string]any{
		{"type": "builds", "id": "B2", "attributes": map[string]any{"version": "2", "processingState": "VALID", "uploadedDate": "2026-12-25T06:10:00Z"}},
	}}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	p8 := writeP8(t, t.TempDir())
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")
	t.Setenv("ASC_KEY_ID", "TESTKEY123")
	t.Setenv("ASC_ISSUER_ID", "issuer")
	t.Setenv("ASC_KEY_P8_PATH", p8)

	r := runCLI("", "--json", "--dir", dir, "ship", "--repo", "acme/demo", "--ref", "main")
	if r.code != 0 {
		t.Fatalf("ship: %d %s %s", r.code, r.stdout, r.stderr)
	}
	m := decodeJSON(t, r.stdout)
	tf := m["testflight"].(map[string]any)
	if tf["processing_state"] != "VALID" || tf["url"] != "https://appstoreconnect.apple.com/apps/APP123/testflight/ios" {
		t.Fatalf("testflight: %s", r.stdout)
	}
	in := mgh.dispatches[0]["inputs"].(map[string]any)
	if in["mode"] != "ship" {
		t.Fatalf("mode = %v", in["mode"])
	}

	t.Setenv("ASC_KEY_ID", "")
	r = runCLI("", "--dir", dir, "ship", "--repo", "acme/demo")
	if r.code != 0 || !strings.Contains(r.stdout, "skipping TestFlight") {
		t.Fatalf("ship without ASC: %d %s %s", r.code, r.stdout, r.stderr)
	}
}

func TestShipFailureParsesLogs(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("failure")
	mgh.logs = "2026-12-25T06:00:00Z error: exportArchive: No signing certificate \"iOS Distribution\" found\n** EXPORT FAILED **\n"
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")
	r := runCLI("", "--json", "--dir", dir, "ship", "--repo", "acme/demo")
	if r.code != 1 {
		t.Fatalf("exit = %d %s", r.code, r.stdout)
	}
	m := decodeJSON(t, r.stdout)
	if m["ok"] != false || len(m["diagnostics"].([]any)) != 2 {
		t.Fatalf("json: %s", r.stdout)
	}
}
