package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadOmitsCapabilitiesByDefault(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "app_name: Demo\nbundle_id: com.example.demo\n")
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Capabilities != nil {
		t.Fatalf("capabilities = %+v, want nil", c.Capabilities)
	}
	if c.Capabilities.Enabled() {
		t.Fatal("nil capabilities should not be enabled")
	}
	if types := c.Capabilities.Types(); types != nil {
		t.Fatalf("types = %v, want nil", types)
	}
}

func TestLoadValidCapabilities(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, `app_name: Demo
bundle_id: com.example.demo
capabilities:
  push_notifications: true
  sign_in_with_apple: true
  app_groups:
    - group.com.example.demo
    - group.com.example.shared
  icloud_containers:
    - iCloud.com.example.demo
  associated_domains:
    - applinks:example.com
    - webcredentials:example.com
    - applinks:*.example.com
`)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Capabilities.Enabled() {
		t.Fatal("expected capabilities enabled")
	}
	want := []string{CapabilityPushNotifications, CapabilitySignInWithApple, CapabilityAppGroups, CapabilityICloud, CapabilityAssociatedDomains}
	got := c.Capabilities.Types()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("types = %v, want %v", got, want)
	}
}

func TestEmptyCapabilitiesBlockIsDisabled(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, "app_name: Demo\nbundle_id: com.example.demo\ncapabilities: {}\n")
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Capabilities == nil {
		t.Fatal("empty block should decode to a non-nil struct")
	}
	if c.Capabilities.Enabled() {
		t.Fatal("empty capabilities block should be disabled")
	}
}

func TestCapabilitiesValidation(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"app group missing prefix", "app_groups: [com.example.demo]", `invalid app_groups entry "com.example.demo"`},
		{"app group bad chars", "app_groups: [group.com.example.demo!]", `invalid app_groups entry`},
		{"app group empty", "app_groups: [\"\"]", "invalid app_groups entry: empty value"},
		{"app group duplicate", "app_groups: [group.com.example.demo, group.com.example.demo]", "duplicate"},
		{"icloud missing prefix", "icloud_containers: [com.example.demo]", `invalid icloud_containers entry "com.example.demo"`},
		{"icloud wrong case", "icloud_containers: [icloud.com.example.demo]", `invalid icloud_containers entry`},
		{"icloud bad chars", "icloud_containers: [iCloud.com.example.demo/x]", `invalid icloud_containers entry`},
		{"associated missing colon", "associated_domains: [example.com]", `invalid associated_domains entry "example.com"`},
		{"associated missing domain", "associated_domains: [applinks:]", `invalid associated_domains entry`},
		{"associated spaces", "associated_domains: [\"applinks: example.com\"]", `invalid associated_domains entry`},
		{"unknown field", "unknown_capability: true", "parse zeromac.yml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeConfig(t, dir, "app_name: Demo\nbundle_id: com.example.demo\ncapabilities:\n  "+tc.yaml+"\n")
			_, err := Load(dir)
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}

func TestSaveOmitsNilCapabilities(t *testing.T) {
	dir := t.TempDir()
	c := &Config{AppName: "Demo", BundleID: "com.example.demo", Scheme: "Demo", MinIOS: "17.0", MacOSRunner: DefaultRunner, WorkflowFile: DefaultWorkflowFile}
	if err := c.Save(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "capabilities") {
		t.Fatalf("saved config should omit capabilities:\n%s", data)
	}
}

func TestEntitlementsRelPath(t *testing.T) {
	if got := EntitlementsRelPath("Demo"); got != "Demo/Demo.entitlements" {
		t.Fatalf("path = %q", got)
	}
}
