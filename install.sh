#!/bin/sh
# Install drrehearsal from GitHub Releases.
#
#   curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh
#
# Environment:
#   VERSION       release tag to install, e.g. v0.5.1 (default: latest)
#   INSTALL_DIR   where to put the binary (default: ~/.local/bin)
#   NO_VERIFY=1   skip checksum verification (not recommended)
#
# Supports macOS and Linux on amd64 and arm64. No sudo is needed: the default
# install directory is owned by you. Pass INSTALL_DIR=/usr/local/bin to put it
# somewhere global, or add ~/.local/bin to PATH once.
set -eu

REPO="fadewalk/drrehearsal"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${VERSION:-latest}"

fail() {
    printf 'install: %s\n' "$1" >&2
    exit 1
}

need() {
    command -v "$1" >/dev/null 2>&1 || fail "missing required command: $1"
}

need uname
need tar
need curl

# --- platform ---------------------------------------------------------------

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
    darwin|linux) ;;
    *) fail "unsupported OS '$os' (this script covers macOS and Linux; for Windows download the .zip from https://github.com/$REPO/releases)" ;;
esac

machine=$(uname -m)
case "$machine" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) fail "unsupported architecture '$machine'" ;;
esac

# --- version ----------------------------------------------------------------

if [ "$VERSION" = "latest" ]; then
    # Follow the /releases/latest redirect; it costs one request and is not
    # subject to the API rate limit that bites on shared CI egress.
    final=$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") \
        || fail "could not resolve the latest release; pass VERSION=vX.Y.Z explicitly"
    VERSION=${final##*/}
fi
case "$VERSION" in
    v*) ;;
    *) VERSION="v$VERSION" ;;
esac
version_number=${VERSION#v}

asset="drrehearsal_${version_number}_${os}_${arch}.tar.gz"
base="https://github.com/$REPO/releases/download/$VERSION"

# --- download ---------------------------------------------------------------

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t drrehearsal)
trap 'rm -rf "$tmp"' EXIT INT TERM

printf 'install: drrehearsal %s (%s/%s) -> %s\n' "$version_number" "$os" "$arch" "$INSTALL_DIR"

curl -fsSL -o "$tmp/$asset" "$base/$asset" \
    || fail "download failed: $base/$asset (does $VERSION exist for $os/$arch?)"

if [ "${NO_VERIFY:-0}" != "1" ]; then
    curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt" \
        || fail "could not download checksums.txt"
    grep " $asset\$" "$tmp/checksums.txt" > "$tmp/$asset.sha256" \
        || fail "no checksum entry for $asset"
    if command -v sha256sum >/dev/null 2>&1; then
        (cd "$tmp" && sha256sum -c "$asset.sha256" >/dev/null) \
            || fail "checksum mismatch for $asset"
    elif command -v shasum >/dev/null 2>&1; then
        (cd "$tmp" && shasum -a 256 -c "$asset.sha256" >/dev/null) \
            || fail "checksum mismatch for $asset"
    else
        printf 'install: no sha256sum or shasum found; skipping checksum verification\n' >&2
    fi
fi

tar -xzf "$tmp/$asset" -C "$tmp" drrehearsal \
    || fail "archive did not contain drrehearsal"

# --- install ----------------------------------------------------------------

mkdir -p "$INSTALL_DIR"
install -m 0755 "$tmp/drrehearsal" "$INSTALL_DIR/drrehearsal" \
    || fail "could not write to $INSTALL_DIR (set INSTALL_DIR to a directory you own)"

"$INSTALL_DIR/drrehearsal" version

case ":$PATH:" in
    *":$INSTALL_DIR:"*) ;;
    *)
        printf '\n%s is not on PATH yet. Add it with:\n' "$INSTALL_DIR"
        printf '  export PATH="%s:$PATH"\n' "$INSTALL_DIR"
        ;;
esac

printf 'next: drrehearsal run examples/01-hello.yaml\n'