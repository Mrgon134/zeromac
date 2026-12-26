package cli

import (
	"fmt"
	"strings"
)

const mainHelp = `zeromac %s - build, sign and ship native Swift/SwiftUI iOS apps to TestFlight
and App Store Connect from Windows or Linux, without owning a Mac.

Usage:
  zeromac [global flags] <command> [flags]

Commands:
  init <AppName>     Scaffold a SwiftUI iOS project, XcodeGen spec and GitHub Actions workflow
  doctor             Check project, git, GitHub auth, and App Store Connect credentials
  signing setup      Create an iOS distribution certificate, App Store profile and GitHub secrets
                     (enables optional capabilities from zeromac.yml and writes .entitlements)
  build              Compile the app on a GitHub Actions macOS runner and report diagnostics
  ship               Archive, sign and upload the app to App Store Connect / TestFlight
  parse-log [file|-] Parse Swift/xcodebuild diagnostics from a log file or stdin
  version            Print the version
  help [command]     Show help for a command

Global flags:
  --json             Print structured JSON (for AI coding agents and scripts)
  --dir <path>       Project root (default ".")
  -h, --help         Show help
  -v, --version      Show version

Typical flow:
  zeromac init MyApp
  zeromac doctor
  zeromac signing setup --key-id ABC123DEFG --issuer-id <uuid> --key-path AuthKey_ABC123DEFG.p8
  zeromac build
  zeromac ship
`

var commandHelp = map[string]string{
	"init": `Usage: zeromac init <AppName> [flags]

Scaffolds a native SwiftUI iOS project that needs no Xcode locally:
  Sources/<AppName>App.swift, Sources/ContentView.swift
  Resources/Assets.xcassets (AppIcon 1024x1024, AccentColor)
  project.yml                          XcodeGen spec (Release uses manual App Store signing)
  zeromac.yml                          project configuration
  .github/workflows/zeromac-ios.yml    workflow_dispatch workflow (mode: build | ship)
  .gitignore

Flags:
  --bundle-id <id>   Bundle identifier (default com.example.<appname lowercased>)
  --team-id <id>     Apple Developer Team ID (optional, 10 characters)
  --min-ios <ver>    Minimum iOS version (default 17.0)
  --force            Overwrite previously scaffolded files
`,
	"doctor": `Usage: zeromac doctor

Checks zeromac.yml, project.yml, the workflow file, git and the GitHub remote,
GitHub authentication (GITHUB_TOKEN, GH_TOKEN or "gh auth token"), App Store
Connect credentials (ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_P8_PATH), and, when a
token is available, whether the six required Actions secrets exist.
When capabilities are set in zeromac.yml, warns if the .entitlements file is missing.

Exit code is 1 if any check fails.
`,
	"signing setup": `Usage: zeromac signing setup [flags]

Creates signing assets without Keychain or OpenSSL, using native Go crypto:
  1. Generates an RSA-2048 key and a PKCS#10 CSR
  2. Creates an IOS_DISTRIBUTION certificate via the App Store Connect API
  3. Bundles key + certificate into a password-protected .p12
  4. Looks up or registers the bundle ID
  5. Enables any capabilities listed in zeromac.yml on that bundle ID
     (POST /v1/bundleIdCapabilities) and writes <AppName>/<AppName>.entitlements
  6. Creates an IOS_APP_STORE provisioning profile
  7. Uploads ASC_KEY_P8, ASC_KEY_ID, ASC_ISSUER_ID, IOS_DIST_P12_BASE64,
     IOS_DIST_P12_PASSWORD and IOS_PROVISION_PROFILE_BASE64 as encrypted
     GitHub Actions secrets

Local copies are written to --out-dir (default .zeromac/signing, gitignored).
--dry-run previews capability and entitlements changes without writing the
.entitlements file or calling App Store Connect.

Flags:
  --key-id <id>         App Store Connect API key ID (or ASC_KEY_ID)
  --issuer-id <uuid>    App Store Connect issuer ID (or ASC_ISSUER_ID)
  --key-path <path>     Path to AuthKey_<id>.p8 (or ASC_KEY_P8_PATH)
  --repo <owner/repo>   GitHub repository (default zeromac.yml github_repo, then git remote origin)
  --p12-password <pw>   Password for the .p12 (default: random 24 characters)
  --out-dir <path>      Where to store local signing files (default .zeromac/signing)
  --skip-upload         Do not upload secrets to GitHub
  --dry-run             Generate key + CSR and verify JWT signing only; no ASC or GitHub changes
`,
	"build": `Usage: zeromac build [flags]

Triggers the zeromac workflow with mode=build on GitHub Actions, waits for it,
and on failure downloads the logs and prints Swift/xcodebuild diagnostics as
"file:line:col: severity: message".

Flags:
  --ref <ref>        Branch or tag to run on (default: current branch, else main)
  --repo <owner/repo>
  --no-wait          Trigger and return immediately
  --timeout <dur>    Maximum time to wait (default 15m)
`,
	"ship": `Usage: zeromac ship [flags]

Triggers the zeromac workflow with mode=ship (archive, sign and upload with xcodebuild -exportArchive),
waits for it, reports diagnostics on failure, and, if App Store Connect
credentials are available, reports the processing state of recent builds.

Flags:
  --ref <ref>        Branch or tag to run on (default: current branch, else main)
  --repo <owner/repo>
  --no-wait          Trigger and return immediately
  --timeout <dur>    Maximum time to wait (default 25m)
  --build-number <n> CFBundleVersion for this upload (default: the workflow run number);
                     also selects which build TestFlight state to report
  --wait-processing <dur>  Keep polling App Store Connect until the build leaves PROCESSING (default 0)
`,
	"parse-log": `Usage: zeromac parse-log [file|-]

Parses Swift compiler errors, warnings and notes, linker errors, xcodebuild
errors and GitHub Actions annotations from a log file (or stdin with "-" or no
argument). ANSI colors, GitHub timestamps and duplicates are removed.
`,
}

func (a *app) printHelp(topic string) {
	text, ok := commandHelp[topic]
	if topic == "" || !ok {
		text = fmt.Sprintf(mainHelp, Version)
	}
	if a.g.JSON {
		a.emit(map[string]any{"ok": true, "version": Version, "help": strings.TrimRight(text, "\n")})
		return
	}
	fmt.Fprint(a.stdout, text)
}
