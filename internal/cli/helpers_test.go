package cli

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func mustECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func writeFile(p string, b []byte) error { return os.WriteFile(p, b, 0o600) }

type result struct {
	code   int
	stdout string
	stderr string
}

func runCLI(stdin string, args ...string) result {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb, bytes.NewBufferString(stdin))
	return result{code: code, stdout: out.String(), stderr: errb.String()}
}

func decodeJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, s)
	}
	return m
}

func initProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	r := runCLI("", "--dir", dir, "init", "Demo", "--bundle-id", "com.example.demo")
	if r.code != 0 {
		t.Fatalf("init failed: %s %s", r.stdout, r.stderr)
	}
	return dir
}

func projectPath(dir string, parts ...string) string {
	return filepath.Join(append([]string{dir}, parts...)...)
}
