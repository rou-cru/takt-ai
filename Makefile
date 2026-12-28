.PHONY: test-host test-containerized test-packages lint docs release-check release-snapshot dev first-use bench
.DEFAULT_GOAL := test-host

# Optional extra `docker compose run` flags (e.g. local bind mounts).
DEV_ARGS ?=
# Set to 1 to export the host OpenCode v2 credentials into a temporary mount
# for the container's ephemeral opencode.db (never persisted in the repo).
SYNC_OPENCODE_AUTH ?= 0

define run_compose_service
	@set -eu; \
	auth_tmp=""; \
	cleanup() { if [ -n "$$auth_tmp" ] && [ -d "$$auth_tmp" ]; then rm -rf "$$auth_tmp"; fi; }; \
	trap cleanup EXIT; \
	extra_mount=""; \
	if [ "$(SYNC_OPENCODE_AUTH)" = "1" ]; then \
		opencode_bin="$$(command -v opencode || true)"; \
		if [ -z "$$opencode_bin" ] && [ -x "$$HOME/.opencode/bin/opencode" ]; then \
			opencode_bin="$$HOME/.opencode/bin/opencode"; \
		fi; \
		if [ -z "$$opencode_bin" ]; then \
			echo "error: SYNC_OPENCODE_AUTH=1 requires host opencode CLI (not found in PATH or $$HOME/.opencode/bin/opencode)" >&2; \
			exit 1; \
		fi; \
		auth_tmp="$$(mktemp -d /tmp/takt-opencode-auth.XXXXXX)"; \
		chmod 0700 "$$auth_tmp"; \
		(umask 077 && "$$opencode_bin" auth export > "$$auth_tmp/export.json"); \
		if [ ! -s "$$auth_tmp/export.json" ]; then \
			echo "error: opencode auth export produced an empty file" >&2; \
			exit 1; \
		fi; \
		chmod 0644 "$$auth_tmp/export.json"; \
		extra_mount="-v $$auth_tmp/export.json:/run/opencode-auth/export.json:ro"; \
	fi; \
	set +e; \
	GO_VERSION=$$(awk '$$1=="go"{print $$2}' go.mod) NODE_VERSION=$$(cat .node-version) docker compose run --rm --build $$extra_mount $(DEV_ARGS) $(1); \
	code=$$?; \
	if [ "$$code" -eq 130 ]; then exit 0; fi; \
	exit "$$code"
endef

# Build from the active working tree and drop into the disposable dev container.
# Exit 130 (128+SIGINT) means the interactive session ended cleanly
# (^C or `exit` after one); any other code is a real failure.
dev:
	$(call run_compose_service,dev)

# Build from the active working tree and drop into a clean container without
# Takt AI onboarding so first-use setup and OpenCode TUI can be tested end to end.
first-use:
	$(call run_compose_service,first-use)

# Fail on unclassified, stale, or overlapping package entries before host tests.
test-packages:
	./development/testing/test-packages.sh check

# Tests that do not mutate real user state or execute external binaries.
test-host: test-packages
	go test -race -coverprofile=coverage.out $$(./development/testing/test-packages.sh host)

# Static analysis beyond `go vet`: the standard linter set plus gocyclo, which
# holds production functions to a cyclomatic complexity of 15 (.golangci.yml).
# The linter version is pinned once, in development/quality/go.mod; CI runs this target.
lint:
	go tool -modfile=development/quality/go.mod golangci-lint run ./...

# Filesystem-mutating / binary-executing tests: run inside a disposable
# Docker container (zero host mounts, caches in named Docker volumes).
test-containerized:
	./development/testing/test-containerized.sh

# Regenerate API documentation markdown from Go doc comments into docs/api/
# (gomarkdoc is declared as a Go tool in go.mod). Patterns are explicit:
# gomarkdoc's ./... walk does not skip hidden directories like .dev/
docs:
	go tool gomarkdoc ./takt/... ./development/generate-logo --output docs/api/{{.Dir}}.md

# Validate the GoReleaser config (requires the goreleaser CLI: brew install goreleaser).
release-check:
	goreleaser check

# Local snapshot build without publishing (dist/ output; requires goreleaser).
release-snapshot:
	goreleaser release --snapshot --clean

# Autonomous crew benchmark through Harbor (local Docker). BENCH_MODEL runs the
# orchestrator; the specialists are mixed in development/benchmark/takt_agent.py.
# Defaults cost nothing: a smoke dataset and a free OpenCode Zen model.
BENCH_DATASET ?= hello-world
BENCH_MODEL ?= opencode/nemotron-3.5-super-vl-free
BENCH_ARGS ?=
bench:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o dist/bench/takt-ai ./takt/cli
	PYTHONPATH=. uvx --from harbor==0.24.0 harbor run -d $(BENCH_DATASET) \
	  --agent development.benchmark.takt_agent:TaktOpenCode -m $(BENCH_MODEL) $(BENCH_ARGS)
