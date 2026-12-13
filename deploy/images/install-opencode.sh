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

OPENCODE_VERSION=2.4.5

declare -A OPENCODE_SHA256=(
  [linux-x64]=b8267b620dc96ff1b093c25a601226e315c346b9eb9a5ab0a8be5849ac871c7e
  [linux-arm64]=057ac6274a93efb63f6356d4f3f32b3c76873a787abcdbd913a540c841939bfa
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
