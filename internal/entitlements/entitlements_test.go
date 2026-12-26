package entitlements

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mrgon134/zeromac/internal/config"
)

func TestGenerateDisabled(t *testing.T) {
	if data, ok := Generate(nil); ok || data != nil {
		t.Fatalf("nil caps: ok=%v data=%q", ok, data)
	}
	if data, ok := Generate(&config.Capabilities{}); ok || data != nil {
		t.Fatalf("empty caps: ok=%v data=%q", ok, data)
	}
}

func TestGeneratePlistKeysAndOrder(t *testing.T) {
	caps := &config.Capabilities{
		PushNotifications: true,
		SignInWithApple:   true,
		AppGroups:         []string{"group.com.example.demo", "group.com.example.shared"},
		ICloudContainers:  []string{"iCloud.com.example.demo"},
		AssociatedDomains: []string{"applinks:example.com", "webcredentials:example.com"},
	}
	data, ok := Generate(caps)
	if !ok {
		t.Fatal("expected plist")
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, data)
		}
	}
	s := string(data)
	if !strings.HasPrefix(s, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>") {
		t.Fatalf("missing XML declaration:\n%s", s)
	}
	if !strings.Contains(s, "<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\"") {
		t.Fatalf("missing plist DOCTYPE:\n%s", s)
	}
	wantKeys := []string{
		"aps-environment",
		"com.apple.developer.applesignin",
		"com.apple.security.application-groups",
		"com.apple.developer.icloud-container-identifiers",
		"com.apple.developer.icloud-services",
		"com.apple.developer.associated-domains",
	}
	last := -1
	for _, k := range wantKeys {
		i := strings.Index(s, "<key>"+k+"</key>")
		if i < 0 {
			t.Errorf("missing key %s", k)
			continue
		}
		if i < last {
			t.Errorf("key %s is out of order", k)
		}
		last = i
	}
	for _, want := range []string{
		"<string>production</string>",
		"<string>Default</string>",
		"<string>group.com.example.demo</string>",
		"<string>group.com.example.shared</string>",
		"<string>iCloud.com.example.demo</string>",
		"<string>CloudKit</string>",
		"<string>applinks:example.com</string>",
		"<string>webcredentials:example.com</string>",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("plist missing %s", want)
		}
	}

	again, _ := Generate(caps)
	if string(again) != s {
		t.Fatal("Generate is not deterministic")
	}
}

func TestGenerateOmitsDisabledKeys(t *testing.T) {
	data, ok := Generate(&config.Capabilities{PushNotifications: true})
	if !ok {
		t.Fatal("expected plist")
	}
	s := string(data)
	if !strings.Contains(s, "aps-environment") {
		t.Fatal("missing aps-environment")
	}
	for _, absent := range []string{"applesignin", "application-groups", "icloud", "associated-domains"} {
		if strings.Contains(s, absent) {
			t.Errorf("unexpected %s in push-only plist:\n%s", absent, s)
		}
	}
}

func TestSyncWritesFileAndPatchesProjectYML(t *testing.T) {
	dir := t.TempDir()
	project := "targets:\n  Demo:\n    settings:\n      base:\n        PRODUCT_BUNDLE_IDENTIFIER: com.example.demo\n        PRODUCT_NAME: Demo\n"
	if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		AppName: "Demo",
		Capabilities: &config.Capabilities{
			AppGroups: []string{"group.com.example.demo"},
		},
	}
	rel, err := Sync(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if rel != "Demo/Demo.entitlements" {
		t.Fatalf("rel = %q", rel)
	}
	got, err := os.ReadFile(filepath.Join(dir, "Demo", "Demo.entitlements"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), "com.apple.security.application-groups") {
		t.Fatalf("entitlements:\n%s", got)
	}
	py, _ := os.ReadFile(filepath.Join(dir, "project.yml"))
	if !strings.Contains(string(py), "CODE_SIGN_ENTITLEMENTS: Demo/Demo.entitlements") {
		t.Fatalf("project.yml:\n%s", py)
	}

	// Second sync is idempotent and updates an existing CODE_SIGN_ENTITLEMENTS line.
	if _, err := Sync(dir, cfg); err != nil {
		t.Fatal(err)
	}
	py2, _ := os.ReadFile(filepath.Join(dir, "project.yml"))
	if strings.Count(string(py2), "CODE_SIGN_ENTITLEMENTS:") != 1 {
		t.Fatalf("duplicate CODE_SIGN_ENTITLEMENTS:\n%s", py2)
	}
}

func TestSyncNoopWithoutCapabilities(t *testing.T) {
	dir := t.TempDir()
	orig := "PRODUCT_BUNDLE_IDENTIFIER: com.example.demo\n"
	if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	rel, err := Sync(dir, &config.Config{AppName: "Demo"})
	if err != nil {
		t.Fatal(err)
	}
	if rel != "" {
		t.Fatalf("rel = %q", rel)
	}
	if _, err := os.Stat(filepath.Join(dir, "Demo", "Demo.entitlements")); !os.IsNotExist(err) {
		t.Fatal("entitlements file should not be written")
	}
	got, _ := os.ReadFile(filepath.Join(dir, "project.yml"))
	if string(got) != orig {
		t.Fatalf("project.yml changed:\n%s", got)
	}
}

func TestXMLEscape(t *testing.T) {
	if got := xmlEscape(`a&b<c>"d"`); got != "a&amp;b&lt;c&gt;&quot;d&quot;" {
		t.Fatalf("escape = %q", got)
	}
}
