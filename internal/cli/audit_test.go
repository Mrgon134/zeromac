package cli

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestShipPassesBuildNumberInput(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")
	t.Setenv("ASC_KEY_ID", "")
	t.Setenv("ASC_ISSUER_ID", "")
	t.Setenv("ASC_KEY_P8_PATH", "")

	r := runCLI("", "--json", "--dir", dir, "ship", "--repo", "acme/demo", "--build-number", "1.0.7")
	if r.code != 0 {
		t.Fatalf("ship: %d %s %s", r.code, r.stdout, r.stderr)
	}
	in := mgh.dispatches[0]["inputs"].(map[string]any)
	if in["build_number"] != "1.0.7" || in["mode"] != "ship" {
		t.Fatalf("inputs = %v", in)
	}

	// Without --build-number the input is omitted so the workflow falls back to github.run_number.
	r = runCLI("", "--json", "--dir", dir, "ship", "--repo", "acme/demo")
	if r.code != 0 {
		t.Fatalf("ship: %d %s", r.code, r.stdout)
	}
	in = mgh.dispatches[1]["inputs"].(map[string]any)
	if _, ok := in["build_number"]; ok {
		t.Fatalf("build_number should be omitted: %v", in)
	}

	for _, bad := range []string{"abc", "1.2.3.4", "1.", "-1"} {
		r = runCLI("", "--dir", dir, "ship", "--repo", "acme/demo", "--build-number", bad)
		if r.code != 2 {
			t.Errorf("build-number %q exit = %d, want 2", bad, r.code)
		}
	}
	r = runCLI("", "--dir", dir, "build", "--repo", "acme/demo", "--build-number", "3")
	if r.code != 2 {
		t.Errorf("build --build-number exit = %d, want 2", r.code)
	}
}

func TestSigningSetupDoesNotLeakSecrets(t *testing.T) {
	dir := initProject(t)
	p8 := writeP8(t, t.TempDir())
	p8data, _ := os.ReadFile(p8)
	masc := &mockASC{}
	ascSrv := httptest.NewServer(masc.handler(t))
	defer ascSrv.Close()
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")

	const pw = "VerySecretP12Password"
	for _, jsonMode := range []bool{false, true} {
		args := []string{"--dir", dir, "signing", "setup", "--key-id", "TESTKEY123", "--issuer-id", "issuer", "--key-path", p8, "--repo", "acme/demo", "--p12-password", pw}
		if jsonMode {
			args = append([]string{"--json"}, args...)
		}
		r := runCLI("", args...)
		if r.code != 0 {
			t.Fatalf("setup: %d %s %s", r.code, r.stdout, r.stderr)
		}
		all := r.stdout + r.stderr
		p12b64 := base64.StdEncoding.EncodeToString(mustRead(t, projectPath(dir, ".zeromac", "signing", "distribution.p12")))
		keyBody := strings.Split(strings.TrimSpace(string(p8data)), "\n")[1]
		for _, secret := range []string{pw, "test-token", "PRIVATE KEY-----", keyBody, p12b64, base64.StdEncoding.EncodeToString(masc.profileBytes)} {
			if strings.Contains(all, secret) {
				t.Errorf("secret material leaked to output (json=%v): %.12s", jsonMode, secret)
			}
		}
	}

	if runtime.GOOS != "windows" {
		for _, p := range []string{".zeromac", ".zeromac/signing"} {
			st, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p)))
			if err != nil || st.Mode().Perm() != 0o700 {
				t.Errorf("%s mode = %v, err %v; want 0700", p, st.Mode().Perm(), err)
			}
		}
		for _, p := range []string{"distribution.key.pem", "distribution.p12", "p12-password.txt", "distribution.cer", "appstore.mobileprovision"} {
			st, err := os.Stat(projectPath(dir, ".zeromac", "signing", p))
			if err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("%s mode = %v, err %v; want 0600", p, st.Mode().Perm(), err)
			}
		}
	}
}

func TestSigningSetupTightensExistingPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix permissions")
	}
	dir := initProject(t)
	sd := projectPath(dir, ".zeromac", "signing")
	if err := os.MkdirAll(sd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sd, "distribution.key.pem"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	p8 := writeP8(t, t.TempDir())
	r := runCLI("", "--dir", dir, "signing", "setup", "--dry-run", "--key-id", "K", "--issuer-id", "I", "--key-path", p8)
	if r.code != 0 {
		t.Fatalf("dry-run: %s", r.stderr)
	}
	st, _ := os.Stat(filepath.Join(sd, "distribution.key.pem"))
	if st.Mode().Perm() != 0o600 {
		t.Errorf("existing key mode = %o, want 600", st.Mode().Perm())
	}
	st, _ = os.Stat(sd)
	if st.Mode().Perm() != 0o700 {
		t.Errorf("existing dir mode = %o, want 700", st.Mode().Perm())
	}
}

func TestASCErrorHints(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{401, "authentication failed"},
		{403, "Admin role"},
		{409, "revoke an unused distribution certificate"},
	}
	for _, tc := range cases {
		dir := initProject(t)
		p8 := writeP8(t, t.TempDir())
		status := tc.status
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/acme/demo/actions/secrets/public-key" {
				_, _ = w.Write([]byte(`{"key_id":"k","key":"` + base64.StdEncoding.EncodeToString(make([]byte, 32)) + `"}`))
				return
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"errors":[{"title":"ERR","detail":"detail","code":"C"}]}`))
		}))
		t.Setenv("ZEROMAC_ASC_BASE_URL", srv.URL)
		t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
		t.Setenv("GITHUB_TOKEN", "test-token")
		for _, jsonMode := range []bool{false, true} {
			args := []string{"--dir", dir, "signing", "setup", "--key-id", "K", "--issuer-id", "I", "--key-path", p8, "--repo", "acme/demo"}
			if jsonMode {
				args = append([]string{"--json"}, args...)
			}
			r := runCLI("", args...)
			out := r.stdout + r.stderr
			if r.code != 1 || !strings.Contains(out, tc.want) {
				t.Errorf("status %d json=%v: exit %d output %s", tc.status, jsonMode, r.code, out)
			}
			if strings.Contains(out, "test-token") {
				t.Errorf("token leaked: %s", out)
			}
		}
		srv.Close()
	}
}

func TestShipReportsMissingAppRecord(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	ghSrv := httptest.NewServer(mgh.handler(t))
	defer ghSrv.Close()
	ascSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer ascSrv.Close()
	p8 := writeP8(t, t.TempDir())
	t.Setenv("ZEROMAC_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("ZEROMAC_ASC_BASE_URL", ascSrv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("ZEROMAC_POLL_INTERVAL", "5ms")
	t.Setenv("ASC_KEY_ID", "K")
	t.Setenv("ASC_ISSUER_ID", "I")
	t.Setenv("ASC_KEY_P8_PATH", p8)
	r := runCLI("", "--dir", dir, "ship", "--repo", "acme/demo")
	if r.code != 0 || !strings.Contains(r.stdout, "no App Store Connect app record found") {
		t.Fatalf("ship: %d %s %s", r.code, r.stdout, r.stderr)
	}
}

func TestRepoFlagAcceptsRemoteURLs(t *testing.T) {
	dir := initProject(t)
	mgh := newMockGH("success")
	srv := httptest.NewServer(mgh.handler(t))
	defer srv.Close()
	t.Setenv("ZEROMAC_GITHUB_API_URL", srv.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	for _, repo := range []string{"git@github.com:acme/demo.git", "ssh://git@github.com/acme/demo.git", "https://github.com/acme/demo.git"} {
		r := runCLI("", "--json", "--dir", dir, "build", "--repo", repo, "--no-wait")
		if r.code != 0 {
			t.Fatalf("--repo %s: %d %s %s", repo, r.code, r.stdout, r.stderr)
		}
		if m := decodeJSON(t, r.stdout); m["repo"] != "acme/demo" {
			t.Errorf("--repo %s resolved to %v", repo, m["repo"])
		}
	}
}
