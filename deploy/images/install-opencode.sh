#!/usr/bin/env bash
# Installs the pinned OpenCode v2 CLI into $HOME/.opencode/bin.
#
# This file is the single home of the OpenCode release that Takt images, the
# e2e image and the benchmark agent run. It installs the release's immutable,
# versioned npm artifact (@opencode/cli-<target>@<version>), the same artifact
# OpenCode's own installer downloads, and verifies it against the checksums
# below before extracting anything. The shared installer script at
# opencode.ai/v2/install changes independently of releases, so it is not
# pinned or executed here.
#
# To upgrade: set OPENCODE_VERSION, then set each checksum to the output of
#   curl -fsSL https://registry.npmjs.org/@opencode/cli-<target>/-/cli-<target>-<version>.tgz | sha256sum
set -euo pipefail

OPENCODE_VERSION=2.5.1

declare -A OPENCODE_SHA256=(
  [linux-x64]=1619d2272a1431b2fe3404a630d916b358979af24de908b1edf01048f849e308
  [linux-arm64]=c9d41425539eb25d55270ef97ab8ea24275f533d34d2eb08ce7101fb41207b14
)

case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) target=linux-x64 ;;
  Linux-aarch64 | Linux-arm64) target=linux-arm64 ;;
  *)
    echo "install-opencode: no pinned OpenCode artifact for $(uname -s) $(uname -m); pinned targets: ${!OPENCODE_SHA256[*]}" >&2
    exit 1
    ;;
esac

install_dir="$HOME/.opencode/bin"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

archive="$tmp/cli-$target-$OPENCODE_VERSION.tgz"
curl -fsSL --retry 3 --proto '=https' --tlsv1.2 -o "$archive" \
  "https://registry.npmjs.org/@opencode/cli-$target/-/cli-$target-$OPENCODE_VERSION.tgz"
echo "${OPENCODE_SHA256[$target]}  $archive" | sha256sum -c -
tar -xzf "$archive" -C "$tmp" package/bin/opencode
install -d "$install_dir"
install -m 0755 "$tmp/package/bin/opencode" "$install_dir/opencode"
"$install_dir/opencode" --version
