// Package scaffold generates a native SwiftUI iOS project without Xcode.
package scaffold

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/Mrgon134/zeromac/internal/config"
	"github.com/Mrgon134/zeromac/internal/entitlements"
	"gopkg.in/yaml.v3"
)

// Options controls project generation.
type Options struct {
	Dir      string
	AppName  string
	BundleID string
	TeamID   string
	MinIOS   string
	Force    bool
}

// Result lists what was generated.
type Result struct {
	Dir      string         `json:"dir"`
	AppName  string         `json:"app_name"`
	BundleID string         `json:"bundle_id"`
	Files    []string       `json:"files"`
	Config   *config.Config `json:"config"`
}

type file struct {
	path string
	data []byte
	mode os.FileMode
}

// DefaultBundleID derives com.example.<appname> from an app name.
func DefaultBundleID(app string) string {
	return "com.example." + strings.ToLower(app)
}

// Generate writes the project files into opts.Dir.
func Generate(opts Options) (*Result, error) {
	if err := config.ValidateAppName(opts.AppName); err != nil {
		return nil, err
	}
	if opts.BundleID == "" {
		opts.BundleID = DefaultBundleID(opts.AppName)
	}
	if err := config.ValidateBundleID(opts.BundleID); err != nil {
		return nil, err
	}
	if opts.MinIOS == "" {
		opts.MinIOS = "17.0"
	}
	if err := config.ValidateMinIOS(opts.MinIOS); err != nil {
		return nil, err
	}
	if err := config.ValidateTeamID(opts.TeamID); err != nil {
		return nil, err
	}
	dir := opts.Dir
	if dir == "" {
		dir = "."
	}
	marker := filepath.Join(dir, config.FileName)
	if _, err := os.Stat(marker); err == nil && !opts.Force {
		return nil, fmt.Errorf("%s already exists in %s; pass --force to overwrite the scaffolded files", config.FileName, dir)
	}

	cfg := &config.Config{
		AppName:      opts.AppName,
		BundleID:     opts.BundleID,
		Scheme:       opts.AppName,
		MinIOS:       opts.MinIOS,
		TeamID:       opts.TeamID,
		MacOSRunner:  config.DefaultRunner,
		WorkflowFile: config.DefaultWorkflowFile,
	}
	// Preserve an existing github_repo (and runner choice) on --force re-init.
	if old, err := config.Load(dir); err == nil && opts.Force {
		cfg.GitHubRepo = old.GitHubRepo
		if old.MacOSRunner != "" {
			cfg.MacOSRunner = old.MacOSRunner
		}
		if old.Capabilities.Enabled() {
			cfg.Capabilities = old.Capabilities
		}
	}

	icon, err := AppIconPNG()
	if err != nil {
		return nil, err
	}
	cfgYAML, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}

	app := opts.AppName
	files := []file{
		{"Sources/" + app + "App.swift", []byte(appSwift(app)), 0o644},
		{"Sources/ContentView.swift", []byte(contentViewSwift(app)), 0o644},
		{"Resources/Assets.xcassets/Contents.json", []byte(catalogContents), 0o644},
		{"Resources/Assets.xcassets/AppIcon.appiconset/Contents.json", []byte(appIconContents), 0o644},
		{"Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png", icon, 0o644},
		{"Resources/Assets.xcassets/AccentColor.colorset/Contents.json", []byte(accentContents), 0o644},
		{"project.yml", []byte(projectYML(cfg)), 0o644},
		{config.FileName, append([]byte("# zeromac project configuration. Safe to commit (contains no secrets).\n"), cfgYAML...), 0o644},
		{cfg.WorkflowFile, []byte(workflowYML(cfg)), 0o644},
		{".gitignore", []byte(gitignore), 0o644},
	}
	if cfg.Capabilities.Enabled() {
		plist, _ := entitlements.Generate(cfg.Capabilities)
		files = append(files, file{entitlements.RelPath(app), plist, 0o644})
	}

	// Refuse to clobber unrelated pre-existing files unless --force.
	if !opts.Force {
		for _, f := range files {
			if f.path == ".gitignore" {
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.path))); err == nil {
				return nil, fmt.Errorf("%s already exists in %s; pass --force to overwrite", f.path, dir)
			}
		}
	}

	res := &Result{AppName: app, BundleID: opts.BundleID, Config: cfg}
	if abs, err := filepath.Abs(dir); err == nil {
		res.Dir = abs
	} else {
		res.Dir = dir
	}
	for _, f := range files {
		p := filepath.Join(dir, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if f.path == ".gitignore" {
			if err := mergeGitignore(p, f.data); err != nil {
				return nil, err
			}
		} else if err := os.WriteFile(p, f.data, f.mode); err != nil {
			return nil, err
		}
		res.Files = append(res.Files, f.path)
	}
	return res, nil
}

// mergeGitignore creates .gitignore or appends missing zeromac entries.
func mergeGitignore(p string, want []byte) error {
	existing, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return os.WriteFile(p, want, 0o644)
	}
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(existing), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, l := range strings.Split(string(want), "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || have[t] {
			continue
		}
		add = append(add, t)
	}
	if len(add) == 0 {
		return nil
	}
	out := string(existing)
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	out += "\n# zeromac\n" + strings.Join(add, "\n") + "\n"
	return os.WriteFile(p, []byte(out), 0o644)
}

func appSwift(app string) string {
	return fmt.Sprintf(`import SwiftUI

@main
struct %sApp: App {
    var body: some Scene {
        WindowGroup {
            ContentView()
        }
    }
}
`, app)
}

func contentViewSwift(app string) string {
	return fmt.Sprintf(`import SwiftUI

struct ContentView: View {
    var body: some View {
        VStack(spacing: 16) {
            Image(systemName: "iphone.gen3")
                .font(.system(size: 56, weight: .light))
                .foregroundStyle(.tint)
            Text("Hello from %s")
                .font(.title.bold())
            Text("Built, signed and shipped with zeromac.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
        }
        .padding()
    }
}

#Preview {
    ContentView()
}
`, app)
}

const catalogContents = `{
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
`

const appIconContents = `{
  "images" : [
    {
      "filename" : "AppIcon.png",
      "idiom" : "universal",
      "platform" : "ios",
      "size" : "1024x1024"
    }
  ],
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
`

const accentContents = `{
  "colors" : [
    {
      "color" : {
        "color-space" : "srgb",
        "components" : {
          "alpha" : "1.000",
          "blue" : "0.965",
          "green" : "0.478",
          "red" : "0.180"
        }
      },
      "idiom" : "universal"
    }
  ],
  "info" : {
    "author" : "xcode",
    "version" : 1
  }
}
`

const gitignore = `# Xcode (generated on the macOS runner by XcodeGen)
*.xcodeproj
*.xcworkspace
xcuserdata/
DerivedData/
build/

# Signing material and local zeromac state - never commit
*.p8
*.p12
*.cer
*.mobileprovision
*.certSigningRequest
.zeromac/

# OS
.DS_Store
Thumbs.db
`

func projectYML(c *config.Config) string {
	return fmt.Sprintf(`# XcodeGen spec. The .xcodeproj is generated on the macOS runner by "xcodegen generate".
name: %[1]s
options:
  deploymentTarget:
    iOS: "%[3]s"
  createIntermediateGroups: true
settings:
  base:
    SWIFT_VERSION: "5.0"
    TARGETED_DEVICE_FAMILY: "1,2"
targets:
  %[1]s:
    type: application
    platform: iOS
    deploymentTarget: "%[3]s"
    sources:
      - path: Sources
      - path: Resources/Assets.xcassets
    info:
      path: Info.plist
      properties:
        CFBundleDisplayName: %[1]s
        CFBundleShortVersionString: "1.0"
        CFBundleVersion: "$(CURRENT_PROJECT_VERSION)"
        ITSAppUsesNonExemptEncryption: false
        UILaunchScreen: {}
        UISupportedInterfaceOrientations:
          - UIInterfaceOrientationPortrait
          - UIInterfaceOrientationLandscapeLeft
          - UIInterfaceOrientationLandscapeRight
    settings:
      base:
        PRODUCT_BUNDLE_IDENTIFIER: %[2]s
        PRODUCT_NAME: "$(TARGET_NAME)"
        MARKETING_VERSION: "1.0"
        CURRENT_PROJECT_VERSION: "1"
        GENERATE_INFOPLIST_FILE: YES
        ASSETCATALOG_COMPILER_APPICON_NAME: AppIcon
        ASSETCATALOG_COMPILER_GLOBAL_ACCENT_COLOR_NAME: AccentColor
        DEVELOPMENT_TEAM: "%[4]s"%[5]s
      configs:
        Debug:
          CODE_SIGN_STYLE: Automatic
        Release:
          # Manual signing for App Store distribution. DEVELOPMENT_TEAM and
          # PROVISIONING_PROFILE_SPECIFIER are passed on the xcodebuild command
          # line by the zeromac workflow (read from the installed profile).
          CODE_SIGN_STYLE: Manual
          CODE_SIGN_IDENTITY: "Apple Distribution"
          PROVISIONING_PROFILE_SPECIFIER: ""
schemes:
  %[1]s:
    build:
      targets:
        %[1]s: all
    run:
      config: Debug
    archive:
      config: Release
`, c.AppName, c.BundleID, c.MinIOS, c.TeamID, entitlementsSetting(c))
}

func entitlementsSetting(c *config.Config) string {
	if c == nil || !c.Capabilities.Enabled() {
		return ""
	}
	return "\n        CODE_SIGN_ENTITLEMENTS: " + entitlements.RelPath(c.AppName)
}

func workflowYML(c *config.Config) string {
	return fmt.Sprintf(`# Generated by zeromac. Builds and ships the iOS app on a GitHub-hosted macOS runner.
name: zeromac iOS

on:
  workflow_dispatch:
    inputs:
      mode:
        description: "build = compile for the iOS Simulator (no signing); ship = archive, sign and upload to App Store Connect / TestFlight"
        required: true
        default: build
        type: choice
        options:
          - build
          - ship
      build_number:
        description: "CFBundleVersion (CURRENT_PROJECT_VERSION) for ship. Leave empty to use the workflow run number, which always increases."
        required: false
        default: ""
        type: string

env:
  ZEROMAC_SCHEME: %[2]s
  ZEROMAC_PROJECT: %[1]s.xcodeproj
  ZEROMAC_BUNDLE_ID: %[3]s

jobs:
  ios:
    runs-on: %[4]s
    timeout-minutes: 45
    steps:
      - name: Checkout
        uses: actions/checkout@v4

      - name: Show toolchain
        run: |
          xcodebuild -version
          swift --version

      - name: Generate Xcode project
        run: |
          if ! command -v xcodegen >/dev/null 2>&1; then
            brew install xcodegen
          fi
          xcodegen --version
          xcodegen generate
          ls -la

      - name: Build (Debug, iOS Simulator, unsigned)
        if: inputs.mode == 'build'
        run: |
          set -o pipefail
          xcodebuild \
            -project "$ZEROMAC_PROJECT" \
            -scheme "$ZEROMAC_SCHEME" \
            -configuration Debug \
            -destination 'generic/platform=iOS Simulator' \
            CODE_SIGNING_ALLOWED=NO \
            build

      - name: Archive, sign and upload to App Store Connect
        if: inputs.mode == 'ship'
        env:
          ASC_KEY_P8: ${{ secrets.ASC_KEY_P8 }}
          ASC_KEY_ID: ${{ secrets.ASC_KEY_ID }}
          ASC_ISSUER_ID: ${{ secrets.ASC_ISSUER_ID }}
          IOS_DIST_P12_BASE64: ${{ secrets.IOS_DIST_P12_BASE64 }}
          IOS_DIST_P12_PASSWORD: ${{ secrets.IOS_DIST_P12_PASSWORD }}
          IOS_PROVISION_PROFILE_BASE64: ${{ secrets.IOS_PROVISION_PROFILE_BASE64 }}
          BUILD_NUM: ${{ inputs.build_number || github.run_number }}
        run: |
          set -euo pipefail
          if ! [[ "$BUILD_NUM" =~ ^[0-9]+(\.[0-9]+){0,2}$ ]]; then
            echo "error: build_number '$BUILD_NUM' is invalid; use one to three period-separated integers (e.g. 42 or 1.0.3)"
            exit 1
          fi
          echo "Using CFBundleVersion $BUILD_NUM"
          for v in ASC_KEY_P8 ASC_KEY_ID ASC_ISSUER_ID IOS_DIST_P12_BASE64 IOS_DIST_P12_PASSWORD IOS_PROVISION_PROFILE_BASE64; do
            if [ -z "${!v}" ]; then
              echo "error: missing repository secret $v (run 'zeromac signing setup' on your machine)"
              exit 1
            fi
          done

          WORK="$RUNNER_TEMP/zeromac"
          umask 077
          mkdir -p "$WORK"
          KEYCHAIN_PATH="$WORK/zeromac.keychain-db"
          KEYCHAIN_PASSWORD="$(openssl rand -hex 24)"
          echo "KEYCHAIN_PATH=$KEYCHAIN_PATH" >> "$GITHUB_ENV"

          printf '%%s' "$IOS_DIST_P12_BASE64" | base64 -D > "$WORK/dist.p12"
          printf '%%s' "$IOS_PROVISION_PROFILE_BASE64" | base64 -D > "$WORK/profile.mobileprovision"

          # Temporary keychain holding the distribution identity.
          security create-keychain -p "$KEYCHAIN_PASSWORD" "$KEYCHAIN_PATH"
          security set-keychain-settings -lut 21600 "$KEYCHAIN_PATH"
          security unlock-keychain -p "$KEYCHAIN_PASSWORD" "$KEYCHAIN_PATH"
          security import "$WORK/dist.p12" -k "$KEYCHAIN_PATH" -P "$IOS_DIST_P12_PASSWORD" \
            -T /usr/bin/codesign -T /usr/bin/security -T /usr/bin/productbuild
          security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$KEYCHAIN_PASSWORD" "$KEYCHAIN_PATH" >/dev/null
          security list-keychains -d user -s "$KEYCHAIN_PATH" $(security list-keychains -d user | sed 's/"//g')
          security find-identity -v -p codesigning "$KEYCHAIN_PATH"

          # Install the provisioning profile and read its UUID, name and team.
          security cms -D -i "$WORK/profile.mobileprovision" > "$WORK/profile.plist"
          PROFILE_UUID=$(/usr/libexec/PlistBuddy -c 'Print :UUID' "$WORK/profile.plist")
          PROFILE_NAME=$(/usr/libexec/PlistBuddy -c 'Print :Name' "$WORK/profile.plist")
          TEAM_ID=$(/usr/libexec/PlistBuddy -c 'Print :TeamIdentifier:0' "$WORK/profile.plist")
          PROFILE_DIR="$HOME/Library/MobileDevice/Provisioning Profiles"
          mkdir -p "$PROFILE_DIR"
          cp "$WORK/profile.mobileprovision" "$PROFILE_DIR/$PROFILE_UUID.mobileprovision"
          echo "Profile: $PROFILE_NAME ($PROFILE_UUID), Team: $TEAM_ID"

          # Escape XML special characters before embedding values in the plist.
          xml_escape() {
            printf '%%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'
          }
          PROFILE_NAME_XML="$(xml_escape "$PROFILE_NAME")"
          TEAM_ID_XML="$(xml_escape "$TEAM_ID")"
          BUNDLE_ID_XML="$(xml_escape "$ZEROMAC_BUNDLE_ID")"

          # Export options: manual App Store Connect signing, uploaded directly by xcodebuild.
          EXPORT_PLIST="$WORK/ExportOptions.plist"
          cat > "$EXPORT_PLIST" <<PLIST
          <?xml version="1.0" encoding="UTF-8"?>
          <!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
          <plist version="1.0">
          <dict>
            <key>method</key>
            <string>app-store-connect</string>
            <key>destination</key>
            <string>upload</string>
            <key>signingStyle</key>
            <string>manual</string>
            <key>teamID</key>
            <string>$TEAM_ID_XML</string>
            <key>signingCertificate</key>
            <string>Apple Distribution</string>
            <key>provisioningProfiles</key>
            <dict>
              <key>$BUNDLE_ID_XML</key>
              <string>$PROFILE_NAME_XML</string>
            </dict>
            <key>uploadSymbols</key>
            <true/>
          </dict>
          </plist>
          PLIST
          # Remove the YAML block indentation so the plist is well-formed.
          sed -i '' -e 's/^          //' "$EXPORT_PLIST"
          plutil -lint "$EXPORT_PLIST"

          ARCHIVE="$WORK/$ZEROMAC_SCHEME.xcarchive"
          xcodebuild \
            -project "$ZEROMAC_PROJECT" \
            -scheme "$ZEROMAC_SCHEME" \
            -configuration Release \
            -destination 'generic/platform=iOS' \
            -archivePath "$ARCHIVE" \
            DEVELOPMENT_TEAM="$TEAM_ID" \
            CODE_SIGN_STYLE=Manual \
            CODE_SIGN_IDENTITY="Apple Distribution" \
            PROVISIONING_PROFILE_SPECIFIER="$PROFILE_NAME" \
            OTHER_CODE_SIGN_FLAGS="--keychain $KEYCHAIN_PATH" \
            CURRENT_PROJECT_VERSION="$BUILD_NUM" \
            archive

          # Upload straight to App Store Connect with xcodebuild (destination: upload).
          # The API key is passed explicitly, so no key needs to live in ~/.appstoreconnect.
          KEY_PATH="$WORK/AuthKey_$ASC_KEY_ID.p8"
          (umask 077 && printf '%%s' "$ASC_KEY_P8" > "$KEY_PATH")

          xcodebuild -exportArchive \
            -archivePath "$ARCHIVE" \
            -exportPath "$WORK/export" \
            -exportOptionsPlist "$EXPORT_PLIST" \
            -authenticationKeyPath "$KEY_PATH" \
            -authenticationKeyID "$ASC_KEY_ID" \
            -authenticationKeyIssuerID "$ASC_ISSUER_ID"

          echo "Upload finished (CFBundleVersion $BUILD_NUM). App Store Connect processes the build before it appears in TestFlight."

      - name: Clean up signing material
        if: always() && inputs.mode == 'ship'
        env:
          ASC_KEY_ID: ${{ secrets.ASC_KEY_ID }}
        run: |
          if [ -n "${KEYCHAIN_PATH:-}" ] && [ -f "$KEYCHAIN_PATH" ]; then
            security delete-keychain "$KEYCHAIN_PATH" || true
          fi
          rm -rf "$RUNNER_TEMP/zeromac"
          rm -rf "$HOME/Library/MobileDevice/Provisioning Profiles"
`, c.AppName, c.Scheme, c.BundleID, c.MacOSRunner)
}

// AppIconPNG renders a 1024x1024 opaque placeholder app icon with a diagonal
// gradient and a simple phone glyph. Replace it with your own artwork.
func AppIconPNG() ([]byte, error) {
	const size = 1024
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	top := color.NRGBA{R: 30, G: 41, B: 99, A: 255}
	bottom := color.NRGBA{R: 118, G: 62, B: 190, A: 255}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			t := float64(x+y) / float64(2*size)
			img.SetNRGBA(x, y, lerp(top, bottom, t))
		}
	}
	cx, cy := float64(size)/2, float64(size)/2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := math.Hypot(float64(x)-cx, float64(y)-cy) / 430
			if d < 1 {
				img.SetNRGBA(x, y, blend(img.NRGBAAt(x, y), color.NRGBA{255, 255, 255, 255}, (1-d)*0.16))
			}
		}
	}
	white := color.NRGBA{255, 255, 255, 255}
	drawRoundedRectOutline(img, 362, 212, 662, 812, 70, 28, white)
	fillRoundedRect(img, 470, 258, 554, 276, 9, white)
	fillRoundedRect(img, 446, 716, 578, 740, 12, color.NRGBA{R: 255, G: 178, B: 94, A: 255})

	// App Store icons must not contain an alpha channel; encode as 8-bit RGB.
	return encodeRGBPNG(img)
}

// encodeRGBPNG writes an image as a PNG with colour type 2 (truecolour, no alpha).
func encodeRGBPNG(img *image.NRGBA) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	raw := make([]byte, 0, h*(1+3*w))
	for y := 0; y < h; y++ {
		raw = append(raw, 0) // filter: none
		for x := 0; x < w; x++ {
			c := img.NRGBAAt(b.Min.X+x, b.Min.Y+y)
			raw = append(raw, c.R, c.G, c.B)
		}
	}
	var idat bytes.Buffer
	zw, err := zlib.NewWriterLevel(&idat, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // colour type: truecolour
	writeChunk(&out, "IHDR", ihdr)
	writeChunk(&out, "IDAT", idat.Bytes())
	writeChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

func writeChunk(out *bytes.Buffer, typ string, data []byte) {
	var l [4]byte
	binary.BigEndian.PutUint32(l[:], uint32(len(data)))
	out.Write(l[:])
	out.WriteString(typ)
	out.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte(typ))
	crc.Write(data)
	binary.BigEndian.PutUint32(l[:], crc.Sum32())
	out.Write(l[:])
}

func lerp(a, b color.NRGBA, t float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return color.NRGBA{f(a.R, b.R), f(a.G, b.G), f(a.B, b.B), 255}
}

func blend(base, over color.NRGBA, a float64) color.NRGBA {
	f := func(x, y uint8) uint8 { return uint8(math.Round(float64(x)*(1-a) + float64(y)*a)) }
	return color.NRGBA{f(base.R, over.R), f(base.G, over.G), f(base.B, over.B), 255}
}

func inRoundedRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx := math.Max(x0+r, math.Min(x, x1-r))
	cy := math.Max(y0+r, math.Min(y, y1-r))
	return math.Hypot(x-cx, y-cy) <= r
}

func fillRoundedRect(img *image.NRGBA, x0, y0, x1, y1, r int, c color.NRGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if inRoundedRect(float64(x)+0.5, float64(y)+0.5, float64(x0), float64(y0), float64(x1), float64(y1), float64(r)) {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}

func drawRoundedRectOutline(img *image.NRGBA, x0, y0, x1, y1, r, w int, c color.NRGBA) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px, py := float64(x)+0.5, float64(y)+0.5
			outer := inRoundedRect(px, py, float64(x0), float64(y0), float64(x1), float64(y1), float64(r))
			inner := inRoundedRect(px, py, float64(x0+w), float64(y0+w), float64(x1-w), float64(y1-w), float64(math.Max(float64(r-w), 0)))
			if outer && !inner {
				img.SetNRGBA(x, y, c)
			}
		}
	}
}
