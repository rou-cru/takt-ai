#!/usr/bin/env bash
set -Eeuo pipefail

# Optionally import OpenCode v2 credentials exported from the host into this
# container's ephemeral opencode.db so local providers work without mutating
# the host or baking credentials into the image.
if [[ -f /run/opencode-auth/export.json ]]; then
	if [[ ! -s /run/opencode-auth/export.json ]]; then
		echo "first-use-entrypoint: /run/opencode-auth/export.json is empty" >&2
		exit 1
	fi
	opencode auth import --standalone /run/opencode-auth/export.json
fi

exec bash "$@"
