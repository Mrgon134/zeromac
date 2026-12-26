# zeromac

[![CI](https://github.com/Mrgon134/zeromac/actions/workflows/ci.yml/badge.svg)](https://github.com/Mrgon134/zeromac/actions/workflows/ci.yml)

Build, sign and ship native Swift/SwiftUI iOS apps to TestFlight and App Store Connect from Windows or Linux, without owning a Mac.

zeromac is a single Go binary. It scaffolds a SwiftUI project, creates Apple distribution signing assets with native Go crypto (no Keychain, no OpenSSL), stores them as encrypted GitHub Actions secrets, and drives a GitHub-hosted macOS runner that compiles, signs and uploads the app. Compiler errors come back to your terminal as structured diagnostics, which suits both developers and AI coding agents.

> Status: v0.1.0 MVP. The CLI, crypto, App Store Connect API client and GitHub API client are covered by automated tests against mock servers. CI compiles a freshly scaffolded SwiftUI project with XcodeGen and `xcodebuild` on a GitHub-hosted `macos-15` runner. Signing, archive upload and TestFlight have **not yet been run against a real Apple Developer account**. Treat the first real ship as a validation run.

## How it works

```text
 Windows / Linux PC                                   GitHub                         Apple
 ┌──────────────────────────┐
 │ zeromac init MyApp       │  SwiftUI sources, project.yml (XcodeGen),
 │                          │  zeromac.yml, .github/workflows/zeromac-ios.yml
 └────────────┬─────────────┘
              │ git push
              ▼
 ┌──────────────────────────┐   ES256 JWT (.p8)    ┌──────────────────────────────┐
 │ zeromac signing setup    │ ───────────────────► │ App Store Connect API v1     │
 │  RSA-2048 key + CSR      │ ◄─────────────────── │  IOS_DISTRIBUTION cert       │
 │  .p12 (legacy PKCS#12)   │                      │  bundle ID, IOS_APP_STORE    │
 └────────────┬─────────────┘                      │  provisioning profile        │
              │ libsodium sealed box               └──────────────────────────────┘
              ▼
 ┌──────────────────────────┐                      ┌──────────────────────────────┐
 │ 6 Actions secrets        │ ───────────────────► │ GitHub repo secrets          │
 └────────────┬─────────────┘                      └──────────────┬───────────────┘
              │ zeromac build / zeromac ship                      │
              │ workflow_dispatch (mode=build|ship)               ▼
              ▼                                    ┌──────────────────────────────┐
 ┌──────────────────────────┐   poll run, logs     │ macos-15 runner              │
 │ diagnostics              │ ◄─────────────────── │  xcodegen generate           │
 │ file:line:col: error: …  │                      │  build | archive + sign      │
 │ TestFlight state         │ ◄── GET /v1/builds ─ │  exportArchive upload        │
 └──────────────────────────┘                      └──────────────┬───────────────┘
                                                                  ▼
                                                   App Store Connect / TestFlight
```

## Install

The installers download the latest GitHub Release, verify the SHA-256 checksum, and put `zeromac` on your machine. They need a published release.

Windows (PowerShell):

```powershell
irm https://raw.githubusercontent.com/Mrgon134/zeromac/main/scripts/install.ps1 | iex
```

Linux / macOS:

```bash
curl -fsSL https://raw.githubusercontent.com/Mrgon134/zeromac/main/scripts/install.sh | sh
```

The Unix installer writes `~/.local/bin/zeromac`, or `/usr/local/bin/zeromac` when that directory is writable. Set `ZEROMAC_INSTALL_DIR` to override the destination. The Windows installer writes `%LOCALAPPDATA%\zeromac\bin\zeromac.exe` and adds that folder to your user `PATH` if needed.

Release assets:

| Target | File |
| --- | --- |
| windows/amd64 | zeromac-windows-amd64.exe |
| linux/amd64 | zeromac-linux-amd64 |
| linux/arm64 | zeromac-linux-arm64 |
| darwin/arm64 | zeromac-darwin-arm64 |
| darwin/amd64 | zeromac-darwin-amd64 |

Each release also publishes `checksums.txt`.

With Go 1.27 or later:

```bash
go install github.com/Mrgon134/zeromac@latest
```

Build from source:

```bash
git clone https://github.com/Mrgon134/zeromac
cd zeromac
go build -o zeromac .
```

## Quick start

```bash
# 1. Scaffold a SwiftUI project (no Xcode needed)
zeromac init MyApp --bundle-id com.yourname.myapp

# 2. Put it on GitHub (init writes into the current directory, or into --dir)
git init && git add . && git commit -m "Initial commit"
git remote add origin git@github.com:you/myapp.git
git push -u origin main

# 3. Check your setup
zeromac doctor

# 4. Create signing assets and upload them as GitHub Actions secrets
zeromac signing setup --key-id ABC123DEFG --issuer-id 69a6de84-... --key-path AuthKey_ABC123DEFG.p8

# 5. Compile on a macOS runner
zeromac build

# 6. Archive, sign and upload to App Store Connect / TestFlight
zeromac ship
```

Before the first ship, create the app record once in App Store Connect (Apps, +, New App) with the same bundle ID. Apple does not allow creating app records through the public API, and uploads are rejected if the record does not exist.

## Commands

Global flags, accepted anywhere on the command line:

| Flag | Meaning |
| --- | --- |
| --json | Structured JSON on stdout, for scripts and AI coding agents |
| --dir <path> | Project root (default .) |
| -h, --help | Help, or help for a command |
| -v, --version | Prints `zeromac` and the version (`0.1.0` for source builds; tagged releases inject the tag without the `v` prefix) |

### zeromac init <AppName> [--bundle-id com.example.app] [--team-id TEAMID] [--min-ios 17.0] [--force]

Creates:

- Sources/<AppName>App.swift and Sources/ContentView.swift
- Resources/Assets.xcassets with a generated 1024x1024 opaque AppIcon PNG and an AccentColor
- project.yml, an XcodeGen spec. Release uses manual signing with Apple Distribution; DEVELOPMENT_TEAM and PROVISIONING_PROFILE_SPECIFIER are passed by the workflow.
- zeromac.yml with app_name, bundle_id, scheme, min_ios, team_id, github_repo, macos_runner (macos-15) and workflow_file
- .github/workflows/zeromac-ios.yml
- .gitignore that excludes *.p8, *.p12, *.mobileprovision, .zeromac/, *.xcodeproj and build/

Existing scaffolded files are not overwritten unless --force is given. An existing .gitignore is extended rather than replaced.

### zeromac doctor [--repo owner/repo]

Checks zeromac.yml, project.yml, the workflow file, git and the GitHub origin remote, GitHub authentication (GITHUB_TOKEN, GH_TOKEN, or gh auth token), App Store Connect credentials (ASC_KEY_ID, ASC_ISSUER_ID, ASC_KEY_P8_PATH), and, when a token and repository are known, whether the six Actions secrets exist. Prints a PASS/WARN/FAIL table, or JSON with --json. Exits 1 if any check fails.

### zeromac signing setup [--key-id ID] [--issuer-id UUID] [--key-path AuthKey.p8] [--repo owner/repo] [--p12-password pw] [--out-dir .zeromac/signing] [--skip-upload] [--dry-run]

1. Generates an RSA-2048 key and PKCS#10 CSR in Go.
2. Signs an ES256 JWT (aud appstoreconnect-v1, exp within 20 minutes, raw 64-byte R||S signature) with your .p8 key.
3. Creates an IOS_DISTRIBUTION certificate (POST /v1/certificates).
4. Bundles the key and certificate into a password-protected .p12 using the legacy RC2/3DES PKCS#12 encoding.
5. Finds the bundle ID (GET /v1/bundleIds?filter[identifier]=..., matched exactly) or registers it (POST /v1/bundleIds).
6. If `capabilities` is set in zeromac.yml, lists bundle ID capabilities (GET /v1/bundleIds/{id}/bundleIdCapabilities), enables any that are missing (POST /v1/bundleIdCapabilities), and writes `<AppName>/<AppName>.entitlements`.
7. Creates an IOS_APP_STORE provisioning profile (POST /v1/profiles).
8. Encrypts and uploads ASC_KEY_P8, ASC_KEY_ID, ASC_ISSUER_ID, IOS_DIST_P12_BASE64, IOS_DIST_P12_PASSWORD and IOS_PROVISION_PROFILE_BASE64 to the repository's Actions secrets.

Flags fall back to the ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_P8_PATH environment variables. Local copies are written to .zeromac/signing with private files set to mode 0600. GitHub access is checked before any certificate is created, so a bad token does not use up a distribution certificate slot.

--dry-run generates the key and CSR, signs and verifies a JWT locally, and makes no App Store Connect or GitHub calls. When capabilities are configured it also previews the entitlements file without writing it.

## Capabilities & Entitlements

Capabilities are optional. Existing projects with no `capabilities` block behave exactly as before.

Add a `capabilities` block to `zeromac.yml` when the app needs Apple capabilities:

```yaml
app_name: MyApp
bundle_id: com.yourname.myapp
capabilities:
  push_notifications: true          # PUSH_NOTIFICATIONS
  sign_in_with_apple: true          # APPLE_ID_AUTH
  app_groups:
    - group.com.yourname.myapp      # APP_GROUPS
  icloud_containers:
    - iCloud.com.yourname.myapp     # ICLOUD (CloudKit)
  associated_domains:
    - applinks:example.com          # ASSOCIATED_DOMAINS
```

`zeromac signing setup` then enables each configured capability on the bundle ID (skipping ones already present) **before** creating the App Store profile, writes `MyApp/MyApp.entitlements`, and sets `CODE_SIGN_ENTITLEMENTS` in `project.yml`. `zeromac doctor` warns if capabilities are configured but the `.entitlements` file is missing. `--dry-run` prints the planned capability types and entitlements preview and does not write the file.

For `ICLOUD`, zeromac sends Apple's documented `ICLOUD_VERSION` setting with option `XCODE_6` (CloudKit-compatible).

**Apple Developer Portal caveat:** the public App Store Connect REST API can turn `APP_GROUPS` and `ICLOUD` on for a bundle ID, but it does **not** expose endpoints to create App Group or iCloud container IDs or to assign those IDs to the bundle ID. If `group.…` or `iCloud.…` identifiers are not already registered and linked to the App ID, finish that step in [Certificates, Identifiers & Profiles](https://developer.apple.com/account/resources/identifiers/list) before shipping. A provisioning profile captures entitlements at creation time, so rerun `zeromac signing setup` after changing capabilities or portal assignments.

Live Apple Developer end-to-end validation of capability enablement is still mock-tested, like the rest of signing setup.

### zeromac build [--ref main] [--repo owner/repo] [--no-wait] [--timeout 15m]

Dispatches the workflow with mode=build, finds the run (from the dispatch response, or by listing recent workflow_dispatch runs), and waits for it. On failure it downloads the run's log archive, extracts it in memory and prints Swift and xcodebuild diagnostics as file:line:col: severity: message. The default ref is the current git branch, otherwise main. The repository comes from --repo, then zeromac.yml github_repo, then the origin remote.

### zeromac ship [--ref main] [--repo owner/repo] [--no-wait] [--timeout 25m] [--build-number N] [--wait-processing 10m]

Dispatches mode=ship, which archives and signs the app, then uploads it with `xcodebuild -exportArchive` (`destination: upload`, authenticated with the App Store Connect API key). The build number (`CFBundleVersion`) is `--build-number` if given, otherwise the workflow run number, so repeat uploads are never rejected as duplicates. Failures are reported like build. If App Store Connect credentials are set locally, ship then looks up the app by bundle ID and reports the latest build's processing state (PROCESSING, VALID, INVALID or FAILED) and a TestFlight link. --wait-processing keeps polling until the build leaves PROCESSING or the duration elapses.

### zeromac parse-log [file|-]

Runs the diagnostic parser on a log file or stdin. It handles Swift compiler errors, warnings and notes, linker (ld) and clang errors, xcodebuild errors, GitHub Actions annotations, ANSI colors, GitHub timestamp prefixes and duplicate lines.

## JSON output

Every command supports --json. Errors are reported as {"ok": false, "error": "..."} with exit code 1 (2 for usage errors). Failed builds include a diagnostics array:

```json
{
  "ok": false,
  "command": "build",
  "conclusion": "failure",
  "diagnostics": [
    {
      "file": "/Users/runner/work/demo/demo/Sources/ContentView.swift",
      "line": 12,
      "column": 9,
      "severity": "error",
      "message": "cannot find 'foo' in scope",
      "tool": "compiler"
    }
  ]
}
```

## Requirements

- git, and a GitHub repository whose default workflow file is committed and pushed.
- A GitHub token with permission to dispatch workflows and write Actions secrets (classic token: repo scope; fine-grained: Actions read/write and Secrets read/write).
- An Apple Developer Program membership, and an App Store Connect API key with a role that can manage certificates and profiles (Admin is the safe choice). Download the .p8 once; Apple does not let you download it again.
- An app record in App Store Connect for the bundle ID before uploading.

## Limitations

- No local iOS Simulator, SwiftUI previews or debugger on Windows or Linux. Testing on a device happens through TestFlight after upload.
- ship uploads the build to App Store Connect. It does not submit the build for App Store review; do that in App Store Connect or the TestFlight UI after processing finishes.
- Each signing setup creates a new distribution certificate. Apple limits how many distribution certificates a team can have, so repeated runs can fail until an unused certificate is revoked. zeromac never revokes certificates for you.
- The scaffold targets plain SwiftPM-free SwiftUI apps generated by XcodeGen. Existing .xcodeproj, CocoaPods or storyboard projects are not imported.
- Projects generated by the first v0.1.0 scaffold have a workflow that uses `altool` and a fixed build number 1. Regenerate with `zeromac init <AppName> --force` (this keeps `github_repo`) or update the workflow and `project.yml` by hand.
- `--build-number` must be one to three period-separated integers, and the value must be higher than any build already uploaded for that version.
- Private GitHub repositories get a macOS runner minute multiplier, and public repositories get macOS minutes under GitHub's current Actions pricing. Check GitHub's billing docs.
- Environment overrides ZEROMAC_ASC_BASE_URL, ZEROMAC_GITHUB_API_URL and ZEROMAC_POLL_INTERVAL exist for testing.
- App Group and iCloud container identifiers must be registered and linked to the bundle ID in the Apple Developer Portal; the public App Store Connect API can enable the `APP_GROUPS` and `ICLOUD` capabilities but cannot create or assign those container IDs.

## Roadmap

`zeromac` is 100% open source (MIT). Planned next milestones:

- **Windows Desktop App (GUI):** A native desktop app wrapping the same Go core engine (`init`, `signing setup`, `build`, `ship`, live compiler diagnostics, and TestFlight status) so Windows builders who prefer a visual flow can ship without touching the terminal.
- **Live macOS runner validation:** End-to-end verification of `xcodebuild -exportArchive` upload and `.p12` Keychain import on `macos-15`. CI already compiles the scaffolded Simulator build on `macos-15`.
- **App Store Review submission:** Optional command to attach release notes and submit a processed TestFlight build for App Store review via App Store Connect API.
- **Existing project import:** Support for importing existing SwiftPM / XcodeGen iOS projects without re-scaffolding.

## Development

```bash
go vet ./...
go test -race -count=1 ./...
bash tests/e2e.sh
bash -n scripts/install.sh
```

GitHub Actions runs the same vet, race tests and e2e script on Ubuntu, then scaffolds `SmokeApp` and builds it with real Xcode on `macos-15`. Tagging `v*` publishes stripped `CGO_ENABLED=0` binaries and `checksums.txt` to GitHub Releases.

Verified on 2026-12-25 with Go 1.27.3 on linux/amd64:

- go vet ./...: no findings
- go test -race -count=1 ./...: all packages passed
- tests/e2e.sh: 13 checks passed
- `bash -n scripts/install.sh`: ok
- actionlint on `.github/workflows/ci.yml`, `.github/workflows/release.yml` and the generated app workflow: no findings

## License

MIT. See [LICENSE](LICENSE).
