#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
#
# Assemble the CCU / OpenCCU add-on tarball:
#   openccu-loom-ccu-<version>.tar.gz
#
# The tarball bundles every supported build (amd64 + arm64); the add-on's
# update_script picks the matching one from `uname -m` at install time:
# x86-64 (OVA / generic) and aarch64 (64-bit Pi). 32-bit systems are not
# supported.
#
# Usage:
#   script/build_ccu_addon.sh [version]
#
# Reuse goreleaser's cross-compiled binaries instead of rebuilding by
# pointing BIN_AMD64 / BIN_ARM64 at them (the release workflow
# does this):
#   BIN_AMD64=dist/openccu-loom_linux_amd64*/openccu-loom \
#   BIN_ARM64=dist/openccu-loom_linux_arm64*/openccu-loom \
#   script/build_ccu_addon.sh 1.2.3
#
# When rebuilding from source (no BIN_* set), the SPA must already be
# compiled into internal/north/ui/spa_dist (run `make ui-build` first),
# since the daemon embeds it via //go:embed. The release path sidesteps
# this by reusing goreleaser binaries that already have the SPA embedded.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${1:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}"
VERSION="${VERSION#v}"
SRC="$ROOT/packaging/ccu-addon/ccu"
OUT="${OUT:-$ROOT/dist}"

STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

# hash_line <path relative to the stage> — one line in `sha256sum` format.
hash_line() {
  if command -v sha256sum >/dev/null 2>&1; then
    ( cd "$STAGE" && sha256sum "$1" )
  else
    ( cd "$STAGE" && shasum -a 256 "$1" )
  fi
}

# build_bin <goarch> <goarm> <out-path> <prebuilt-env-var>
build_bin() {
  local goarch="$1" goarm="$2" out="$3" prebuilt="${4:-}"
  if [ -n "${prebuilt}" ] && [ -n "${!prebuilt:-}" ]; then
    # Reused binaries lack the AddonBuild ldflags stamp — build.IsAddon()
    # also detects the add-on at runtime from the install path, which is
    # what keeps release-packaged tarballs (this path) behaving as add-on.
    echo "  reuse ${!prebuilt} -> $(basename "$out")"
    cp "${!prebuilt}" "$out"
    return
  fi
  echo "  build linux/${goarch}${goarm:+v$goarm} -> $(basename "$out")"
  ( cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOARM="$goarm" \
    go build -trimpath \
      -ldflags "-s -w -X github.com/SukramJ/openccu-loom/internal/build.Version=${VERSION} -X github.com/SukramJ/openccu-loom/internal/build.AddonBuild=true" \
      -o "$out" ./cmd/openccu-loom )
}

echo "Staging CCU add-on ${VERSION}"
cp -a "$SRC/." "$STAGE/"
mkdir -p "$STAGE/addon/assets"

build_bin amd64 "" "$STAGE/addon/openccu-loom.amd64" BIN_AMD64
build_bin arm64 "" "$STAGE/addon/openccu-loom.arm64" BIN_ARM64

echo "${VERSION}" > "$STAGE/addon/VERSION"
# The daemon reads assets/openapi.yaml from its working dir at runtime.
cp "$ROOT/assets/openapi.yaml" "$STAGE/addon/assets/openapi.yaml"
# The licence texts travel with the binaries.
cp "$ROOT/LICENSE" "$ROOT/NOTICE" "$ROOT/THIRD-PARTY-NOTICES.md" "$STAGE/addon/"
cp -R "$ROOT/licenses" "$STAGE/addon/licenses"

chmod 755 "$STAGE/update_script" "$STAGE/rc.d/"* "$STAGE/www/"*.cgi
chmod 755 "$STAGE/addon/openccu-loom.amd64" \
          "$STAGE/addon/openccu-loom.arm64"

# The firmware installer runs `sha256sum -c` on every *.sha256 at the top level
# of the unpacked archive, from there, and refuses the install on a mismatch
# (OpenCCU overlay/base/bin/install_addon). So a damaged unpacking is caught even
# though the daemon's downloader already checked the archive as a whole
# (ADR 0057). The installer looks into no subdirectory.
for f in addon/openccu-loom.amd64 addon/openccu-loom.arm64 addon/assets/openapi.yaml update_script; do
  hash_line "$f"
done > "$STAGE/openccu-loom.sha256"

mkdir -p "$OUT"
TARBALL="$OUT/openccu-loom-ccu-${VERSION}.tar.gz"
tar -C "$STAGE" -czf "$TARBALL" .
echo "Wrote ${TARBALL}"
