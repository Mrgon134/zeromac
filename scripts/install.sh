#!/bin/sh
# Install the latest zeromac release on Linux or macOS.
# Usage: curl -fsSL https://raw.githubusercontent.com/Mrgon134/zeromac/main/scripts/install.sh | sh
set -eu

REPO="Mrgon134/zeromac"
API_URL="https://api.github.com/repos/${REPO}/releases/latest"

die() {
  echo "error: $*" >&2
  exit 1
}

need() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required"
}

need curl
need uname
need mktemp
need awk
need chmod
need mkdir
need mv

os_raw="$(uname -s)"
arch_raw="$(uname -m)"

case "$os_raw" in
  Linux) os="linux" ;;
  Darwin) os="darwin" ;;
  *) die "unsupported operating system: $os_raw (Linux and macOS only)" ;;
esac

case "$arch_raw" in
  x86_64 | amd64) arch="amd64" ;;
  aarch64 | arm64) arch="arm64" ;;
  *) die "unsupported architecture: $arch_raw (amd64 and arm64 only)" ;;
esac

asset="zeromac-${os}-${arch}"

if [ -n "${ZEROMAC_INSTALL_DIR:-}" ]; then
  install_dir="$ZEROMAC_INSTALL_DIR"
elif [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
  install_dir="/usr/local/bin"
else
  install_dir="${HOME}/.local/bin"
fi

tmpdir="$(mktemp -d)"
cleanup() {
  rm -rf "$tmpdir"
}
trap cleanup EXIT INT TERM

echo "Fetching latest zeromac release..."
release_json="$(curl -fsSL \
  -H "Accept: application/vnd.github+json" \
  -H "User-Agent: zeromac-install" \
  "$API_URL")" || die "could not fetch latest release from GitHub (is a release published yet?)"

tag="$(printf '%s\n' "$release_json" | awk -F '"' '/"tag_name":/ { print $4; exit }')"
[ -n "$tag" ] || die "latest release response did not include tag_name"

base="https://github.com/${REPO}/releases/download/${tag}"
echo "Downloading ${asset} (${tag})..."
curl -fsSL -H "User-Agent: zeromac-install" -o "${tmpdir}/${asset}" "${base}/${asset}" \
  || die "failed to download ${base}/${asset}"
curl -fsSL -H "User-Agent: zeromac-install" -o "${tmpdir}/checksums.txt" "${base}/checksums.txt" \
  || die "failed to download ${base}/checksums.txt"

expected="$(awk -v name="$asset" '
  $2 == name || $2 == "*" name { print $1; exit }
' "${tmpdir}/checksums.txt")"
[ -n "$expected" ] || die "checksums.txt has no entry for ${asset}"

if command -v sha256sum >/dev/null 2>&1; then
  actual="$(sha256sum "${tmpdir}/${asset}" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
  actual="$(shasum -a 256 "${tmpdir}/${asset}" | awk '{ print $1 }')"
else
  die "sha256sum or shasum is required to verify the download"
fi

if [ "$actual" != "$expected" ]; then
  die "SHA-256 mismatch for ${asset}: got ${actual}, want ${expected}"
fi
echo "SHA-256 verified."

mkdir -p "$install_dir"
chmod +x "${tmpdir}/${asset}"
mv "${tmpdir}/${asset}" "${install_dir}/zeromac"
chmod +x "${install_dir}/zeromac"

echo "Installed ${install_dir}/zeromac"
"${install_dir}/zeromac" --version

case ":${PATH}:" in
  *":${install_dir}:"*)
    echo "zeromac is ready. Run: zeromac --help"
    ;;
  *)
    echo
    echo "Add zeromac to your PATH, then open a new shell:"
    echo "  export PATH=\"${install_dir}:\$PATH\""
    echo "Next: zeromac --help"
    ;;
esac
