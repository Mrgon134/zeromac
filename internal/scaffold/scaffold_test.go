package scaffold

import (
	"bytes"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mrgon134/zeromac/internal/config"
	"gopkg.in/yaml.v3"
)

func TestGenerateProject(t *testing.T) {
	dir := t.TempDir()
	res, err := Generate(Options{Dir: dir, AppName: "MyApp", TeamID: "ABCDE12345"})
	if err != nil {
		t.Fatal(err)
	}
	if res.BundleID != "com.example.myapp" {
		t.Fatalf("bundle = %s", res.BundleID)
	}
	for _, f := range []string{
		"Sources/MyAppApp.swift", "Sources/ContentView.swift",
		"Resources/Assets.xcassets/Contents.json",
		"Resources/Assets.xcassets/AppIcon.appiconset/Contents.json",
		"Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png",
		"Resources/Assets.xcassets/AccentColor.colorset/Contents.json",
		"project.yml", "zeromac.yml", ".github/workflows/zeromac-ios.yml", ".gitignore",
	} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("missing %s", f)
		}
	}

	src, _ := os.ReadFile(filepath.Join(dir, "Sources/MyAppApp.swift"))
	if !strings.Contains(string(src), "@main") || !strings.Contains(string(src), "struct MyAppApp: App") {
		t.Fatalf("app swift:\n%s", src)
	}

	for _, f := range []string{"Resources/Assets.xcassets/Contents.json", "Resources/Assets.xcassets/AppIcon.appiconset/Contents.json", "Resources/Assets.xcassets/AccentColor.colorset/Contents.json"} {
		b, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		var v any
		if err := json.Unmarshal(b, &v); err != nil {
			t.Errorf("%s invalid JSON: %v", f, err)
		}
	}
	iconJSON, _ := os.ReadFile(filepath.Join(dir, "Resources/Assets.xcassets/AppIcon.appiconset/Contents.json"))
	if !strings.Contains(string(iconJSON), `"size" : "1024x1024"`) || !strings.Contains(string(iconJSON), `"platform" : "ios"`) {
		t.Errorf("icon spec: %s", iconJSON)
	}

	icon, _ := os.ReadFile(filepath.Join(dir, "Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png"))
	cfg, err := png.DecodeConfig(bytes.NewReader(icon))
	if err != nil || cfg.Width != 1024 || cfg.Height != 1024 {
		t.Fatalf("icon decode: %v %+v", err, cfg)
	}
	if icon[25] != 2 {
		t.Errorf("icon PNG colour type = %d, want 2 (no alpha)", icon[25])
	}

	var proj map[string]any
	pb, _ := os.ReadFile(filepath.Join(dir, "project.yml"))
	if err := yaml.Unmarshal(pb, &proj); err != nil {
		t.Fatalf("project.yml: %v", err)
	}
	ps := string(pb)
	if !strings.Contains(ps, `CFBundleVersion: "$(CURRENT_PROJECT_VERSION)"`) {
		t.Errorf("project.yml must derive CFBundleVersion from CURRENT_PROJECT_VERSION")
	}
	if strings.Contains(ws0(dir), "altool") {
		t.Errorf("workflow still uses deprecated altool")
	}
	for _, want := range []string{"CODE_SIGN_STYLE: Manual", "CODE_SIGN_IDENTITY: \"Apple Distribution\"", "PROVISIONING_PROFILE_SPECIFIER", "DEVELOPMENT_TEAM: \"ABCDE12345\"", "platform: iOS"} {
		if !strings.Contains(ps, want) {
			t.Errorf("project.yml missing %q", want)
		}
	}

	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if c.Scheme != "MyApp" || c.MinIOS != "17.0" || c.MacOSRunner != "macos-15" || c.WorkflowFile != config.DefaultWorkflowFile {
		t.Fatalf("config = %+v", c)
	}

	wb, _ := os.ReadFile(filepath.Join(dir, ".github/workflows/zeromac-ios.yml"))
	var wf map[string]any
	if err := yaml.Unmarshal(wb, &wf); err != nil {
		t.Fatalf("workflow yaml: %v", err)
	}
	ws := string(wb)
	for _, want := range []string{
		"workflow_dispatch", "runs-on: macos-15", "brew install xcodegen", "xcodegen generate",
		"generic/platform=iOS Simulator", "CODE_SIGNING_ALLOWED=NO",
		"security create-keychain", "IOS_DIST_P12_BASE64", "IOS_DIST_P12_PASSWORD", "IOS_PROVISION_PROFILE_BASE64",
		"security cms -D", "/usr/libexec/PlistBuddy", "Print :UUID", "Print :TeamIdentifier:0",
		"$HOME/Library/MobileDevice/Provisioning Profiles", "<string>app-store-connect</string>", "<string>manual</string>",
		"xcodebuild -exportArchive", "<string>upload</string>", `-authenticationKeyPath "$KEY_PATH"`, `-authenticationKeyID "$ASC_KEY_ID"`, `-authenticationKeyIssuerID "$ASC_ISSUER_ID"`, "BUILD_NUM: ${{ inputs.build_number || github.run_number }}", `CURRENT_PROJECT_VERSION="$BUILD_NUM"`, "archive", "AuthKey_$ASC_KEY_ID.p8",
		"if: always()",
	} {
		if !strings.Contains(ws, want) {
			t.Errorf("workflow missing %q", want)
		}
	}
	gi, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	for _, want := range []string{"*.p8", "*.p12", "*.mobileprovision", ".zeromac/", "*.xcodeproj", "build/"} {
		if !strings.Contains(string(gi), want) {
			t.Errorf(".gitignore missing %q", want)
		}
	}
}

func TestForceProtection(t *testing.T) {
	dir := t.TempDir()
	if _, err := Generate(Options{Dir: dir, AppName: "App"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(Options{Dir: dir, AppName: "App"}); err == nil {
		t.Fatal("second init without --force should fail")
	}
	if _, err := Generate(Options{Dir: dir, AppName: "App", BundleID: "com.acme.app", Force: true}); err != nil {
		t.Fatal(err)
	}
	c, _ := config.Load(dir)
	if c.BundleID != "com.acme.app" {
		t.Fatalf("bundle after force = %s", c.BundleID)
	}
}

func TestExistingFileProtection(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "project.yml"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(Options{Dir: dir, AppName: "App"}); err == nil {
		t.Fatal("expected refusal to overwrite existing project.yml")
	}
}

func TestGitignoreMerge(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules/\n*.p8\n"), 0o644)
	if _, err := Generate(Options{Dir: dir, AppName: "App"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	s := string(b)
	if !strings.Contains(s, "node_modules/") || strings.Count(s, "*.p8") != 1 || !strings.Contains(s, ".zeromac/") {
		t.Fatalf("gitignore:\n%s", s)
	}
}

func TestValidation(t *testing.T) {
	dir := t.TempDir()
	for _, o := range []Options{
		{Dir: dir, AppName: "1bad"},
		{Dir: dir, AppName: "Bad Name"},
		{Dir: dir, AppName: "Ok", BundleID: "nodots"},
		{Dir: dir, AppName: "Ok", MinIOS: "seventeen"},
		{Dir: dir, AppName: "Ok", TeamID: "short"},
	} {
		if _, err := Generate(o); err == nil {
			t.Errorf("expected error for %+v", o)
		}
	}
}

func ws0(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, ".github/workflows/zeromac-ios.yml"))
	return string(b)
}
