#!/usr/bin/env bash
# End-to-end smoke test for the compiled zeromac binary.
# Usage: tests/e2e.sh [path/to/zeromac]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN="$ROOT/dist/zeromac-linux-amd64"
if [ "$#" -ge 1 ]; then BIN="$1"; fi
if [ ! -x "$BIN" ]; then
  echo "building linux binary..."
  (cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o dist/zeromac-linux-amd64 .)
fi
BIN="$(cd "$(dirname "$BIN")" && pwd)/$(basename "$BIN")"

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
PASS=0
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { PASS=$((PASS + 1)); echo "ok  - $*"; }

# Keep the smoke test hermetic: no real GitHub credentials.
unset GITHUB_TOKEN GH_TOKEN ASC_KEY_ID ASC_ISSUER_ID ASC_KEY_P8_PATH || true
export ZEROMAC_ASC_BASE_URL="http://127.0.0.1:1"
export ZEROMAC_GITHUB_API_URL="http://127.0.0.1:1"

echo "binary: $BIN"

VERSION_OUT="$("$BIN" --version)"
echo "$VERSION_OUT" | grep -Eq '^zeromac [^[:space:]]+$' || fail "--version output: $VERSION_OUT"
ok "--version prints 'zeromac <version>' ($VERSION_OUT)"

"$BIN" --json --version | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["ok"] is True and isinstance(d["version"], str) and d["version"]'
ok "--json --version is valid JSON"

"$BIN" --help | grep -q "signing setup" || fail "--help missing commands"
"$BIN" help ship | grep -q -- "--wait-processing" || fail "help ship"
ok "--help and help <command>"

PROJ="$WORK/Demo"
mkdir -p "$PROJ"
"$BIN" --dir "$PROJ" init Demo --bundle-id com.example.demo --team-id ABCDE12345 > "$WORK/init.txt"
for f in Sources/DemoApp.swift Sources/ContentView.swift Resources/Assets.xcassets/Contents.json \
         Resources/Assets.xcassets/AppIcon.appiconset/Contents.json Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png \
         Resources/Assets.xcassets/AccentColor.colorset/Contents.json project.yml zeromac.yml \
         .github/workflows/zeromac-ios.yml .gitignore; do
  [ -f "$PROJ/$f" ] || fail "init did not create $f"
done
grep -q "@main" "$PROJ/Sources/DemoApp.swift" || fail "missing @main"
ok "init scaffolds all project files"

if "$BIN" --dir "$PROJ" init Demo > /dev/null 2>&1; then fail "second init without --force succeeded"; fi
"$BIN" --dir "$PROJ" init Demo --force > /dev/null || fail "init --force failed"
ok "init refuses to overwrite without --force"

WF="$PROJ/.github/workflows/zeromac-ios.yml"
grep -q "<string>upload</string>" "$WF" || fail "workflow does not use destination upload"
grep -q -- "-authenticationKeyPath" "$WF" || fail "workflow missing -authenticationKeyPath"
grep -q 'inputs.build_number || github.run_number' "$WF" || fail "workflow missing run_number fallback"
grep -q 'CFBundleVersion: "$(CURRENT_PROJECT_VERSION)"' "$PROJ/project.yml" || fail "project.yml CFBundleVersion"
if grep -q "altool" "$WF"; then fail "workflow still references altool"; fi
python3 - "$WF" <<'PY'
import sys, yaml, subprocess, tempfile, os
w = yaml.safe_load(open(sys.argv[1]))
for s in w["jobs"]["ios"]["steps"]:
    if "run" in s:
        f = tempfile.NamedTemporaryFile("w", suffix=".sh", delete=False)
        f.write(s["run"]); f.close()
        subprocess.run(["bash", "-n", f.name], check=True)
        os.unlink(f.name)
PY
ok "workflow uploads with xcodebuild -exportArchive (destination upload), auto build number, bash -n clean"

SPACE_DIR="$WORK/dir with spaces"
mkdir -p "$SPACE_DIR"
"$BIN" --dir "$SPACE_DIR" init Spaced --json > /dev/null || fail "init in path with spaces"
[ -f "$SPACE_DIR/zeromac.yml" ] || fail "spaced dir missing zeromac.yml"
ok "--dir with spaces"

python3 - "$PROJ" <<'PY'
import json, sys, glob, os
p = sys.argv[1]
for f in glob.glob(os.path.join(p, "Resources/**/*.json"), recursive=True):
    json.load(open(f))
try:
    import yaml
except ImportError:
    yaml = None
if yaml:
    for f in ["project.yml", "zeromac.yml", ".github/workflows/zeromac-ios.yml"]:
        yaml.safe_load(open(os.path.join(p, f)))
icon = open(os.path.join(p, "Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png"), "rb").read()
assert icon[1:4] == b"PNG" and icon[25] == 2, "icon must be PNG without alpha"
PY
ok "scaffolded JSON/YAML parse and app icon is an opaque PNG"

set +e
"$BIN" --json --dir "$PROJ" doctor > "$WORK/doctor.json"
DOC_EXIT=$?
set -e
[ "$DOC_EXIT" = "1" ] || fail "doctor without git/token should exit 1, got $DOC_EXIT"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d["command"]=="doctor"; assert {"pass","warn","fail"} <= set(d["summary"]); assert all({"name","status","detail"} <= set(c) for c in d["checks"])' "$WORK/doctor.json"
ok "doctor --json schema (exit 1 when checks fail, as expected outside a git repo)"

(cd "$PROJ" && git init -q -b main && git remote add origin git@github.com:acme/demo.git)
"$BIN" --dir "$PROJ" doctor > "$WORK/doctor.txt" || true
grep -qE "PASS +github remote" "$WORK/doctor.txt" || fail "doctor did not detect GitHub remote"
ok "doctor detects git repository and GitHub remote"

cat > "$WORK/build.log" <<'EOF'
2026-12-25T06:00:02.000Z /Users/runner/work/Demo/Demo/Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope
/Users/runner/work/Demo/Demo/Sources/ContentView.swift:14:5: warning: unused variable
ld: symbol(s) not found for architecture arm64
** BUILD FAILED **
EOF
"$BIN" parse-log "$WORK/build.log" 2>/dev/null | grep -q "Sources/ContentView.swift:12:9: error: cannot find 'foo' in scope" || fail "parse-log file"
"$BIN" --json parse-log - < "$WORK/build.log" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["errors"]==3 and d["warnings"]==1, d'
ok "parse-log from file and stdin (text and --json)"

openssl ecparam -name prime256v1 -genkey -noout | openssl pkcs8 -topk8 -nocrypt -out "$WORK/AuthKey_TEST.p8"
"$BIN" --json --dir "$PROJ" signing setup --dry-run --key-id TESTKEY123 \
  --issuer-id 69a6de84-1111-47e3-e053-5b8c7c11a4d1 --key-path "$WORK/AuthKey_TEST.p8" > "$WORK/dry.json"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert d["dry_run"] is True and d["jwt_verified"] is True and d["rsa_key_bits"]==2048, d' "$WORK/dry.json"
openssl req -in "$PROJ/.zeromac/signing/distribution.csr" -noout -verify > /dev/null 2>&1 || fail "CSR signature invalid"
[ "$(stat -c %a "$PROJ/.zeromac/signing/distribution.key.pem")" = "600" ] || fail "private key permissions"
ok "signing setup --dry-run signs/verifies ES256 JWT and writes a valid RSA-2048 CSR (key mode 600)"

if "$BIN" --dir "$PROJ" signing setup --dry-run > /dev/null 2>&1; then fail "dry-run without credentials succeeded"; fi
ok "signing setup without credentials fails clearly"

echo
echo "e2e: $PASS checks passed"
