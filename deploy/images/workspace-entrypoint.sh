#!/usr/bin/env bash
set -Eeuo pipefail

workspace_dir=${TAKT_WORKSPACE_DIR:-/workspace}
server_port=${TAKT_OPENCODE_PORT:-4096}
server_url="http://127.0.0.1:${server_port}"
export TAKT_OPENCODE_URL="$server_url"

cd "$workspace_dir"

# OpenCode v2 always requires Basic Auth as the fixed user "opencode". Own the
# password here instead of letting the server generate it, so the server and
# every PTY it spawns inherit it: `opencode --server` inside the web terminal
# reads OPENCODE_PASSWORD. Without a Secret, persist it mode 0600 in private
# state and never print credential material to logs (brand.md §11).
if [[ -z "${OPENCODE_PASSWORD:-}" ]]; then
	state_dir="${TAKT_STATE_DIR:-${XDG_STATE_HOME:-/home/takt/.local/state}/takt-ai}"
	pw_file="${state_dir}/server-password"
	mkdir -p "$state_dir"
	chmod 0700 "$state_dir"
	if [[ -L "$pw_file" ]]; then
		printf 'workspace bootstrap: refusing symlink at %s\n' "$pw_file" >&2
		exit 1
	fi
	if [[ -s "$pw_file" ]]; then
		OPENCODE_PASSWORD=$(tr -d '\r\n' < "$pw_file")
	fi
	if [[ -z "${OPENCODE_PASSWORD:-}" ]]; then
		OPENCODE_PASSWORD=$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')
		(umask 077 && printf '%s\n' "$OPENCODE_PASSWORD" > "$pw_file")
	fi
	chmod 0600 "$pw_file"
	printf 'workspace bootstrap: server password stored at %s (mode 0600)\n' "$pw_file"
fi
export OPENCODE_PASSWORD

# Load the config overlay matching participation mode and sensitive-path boundary.
case "${TAKT_APPROVALS:-guided}:${TAKT_BOUNDARY:-host}" in
autonomous:sandbox) export OPENCODE_CONFIG="$HOME/.config/opencode/takt/autonomous-sandbox.json" ;;
autonomous:*)       export OPENCODE_CONFIG="$HOME/.config/opencode/takt/autonomous.json" ;;
*:sandbox)          export OPENCODE_CONFIG="$HOME/.config/opencode/takt/sandbox.json" ;;
esac

# Creates the memory store on a fresh volume and starts the memory service before OpenCode.
takt-ai memory start --init

opencode serve --hostname 0.0.0.0 --port "$server_port" &
server_pid=$!

cleanup() {
	status=$?
	trap - EXIT INT TERM
	kill "$server_pid" 2>/dev/null || true
	wait "$server_pid" 2>/dev/null || true
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

api() {
	curl --fail --silent --show-error --user "opencode:$OPENCODE_PASSWORD" "$@"
}

ready=false
for _ in $(seq 1 60); do
	if ! kill -0 "$server_pid" 2>/dev/null; then
		printf 'workspace bootstrap: OpenCode exited before becoming ready\n' >&2
		exit 1
	fi
	if api "$server_url/api/info" >/dev/null 2>&1; then
		ready=true
		break
	fi
	sleep 1
done

if [[ "$ready" != true ]]; then
	printf 'workspace bootstrap: OpenCode API did not become ready\n' >&2
	exit 1
fi

sessions=$(api --get --data-urlencode "directory=$workspace_dir" "$server_url/api/session")
session_id=$(jq -r '[.data[] | select(.time.archived == null)][0].id // empty' <<<"$sessions")
if [[ -n "$session_id" ]]; then
	printf 'workspace bootstrap: existing session %s found for %s\n' "$session_id" "$workspace_dir"
else
	request=$(jq -cn --arg directory "$workspace_dir" '{title:"Workspace",location:{directory:$directory}}')
	created=$(api --request POST --header 'Content-Type: application/json' --data "$request" "$server_url/api/session")
	session_id=$(jq -er '.data.id' <<<"$created")
	printf 'workspace bootstrap: created session %s for %s\n' "$session_id" "$workspace_dir"
fi

wait "$server_pid"
