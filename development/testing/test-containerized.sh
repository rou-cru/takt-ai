#!/usr/bin/env bash
# Container-isolated test runner.
#
# Runs `go test` inside a disposable Go + Node + bun Docker container. The repo
# source is COPIED into the container via a tar pipe on stdin -- no bind mounts at
# all, not even read-only ones. The plugin tests' node_modules come from the image,
# never from the host. The built binary and every file a test writes
# stay inside the container; nothing can touch the host filesystem.
#
# No host or Docker-volume mounts are used. Module and build caches are
# disposable container state and are recreated on each run. The test image's
# layers are cached only when TAKT_TEST_IMAGE_CACHE names a directory (CI keeps
# it between runs; it needs a buildx builder that exports local caches).
#
# Usage:
#   development/testing/test-containerized.sh [go test flags and packages...]
#   development/testing/test-containerized.sh            # runs default FS-touching packages
#
# Passing -coverprofile=<file> (or -coverprofile <file>) copies it out of the
# disposable container onto the host once tests pass, so CI can feed it to
# SonarCloud alongside the host-run coverage.out.

set -euo pipefail

REPO_ROOT=$(CDPATH='' cd -- "$(dirname -- "$0")/../.." && pwd)
IMAGE="takt-test:go1.27-node26"
SEPARATOR="=================================================="
SRC_DIR="/src"
source "$REPO_ROOT/development/testing/test-packages.sh"

# Resolve the final `go test` argument list.
#
# Flags that accept a value (e.g. `-run`, `-bench`) consume the NEXT argument
# as their value, so that argument must NOT be mistaken for a package. The
# space-separated form `-run TestX` must not misclassify `TestX` as a package:
# it starts with no `-`, so without the value-taking flag list it would drop the
# default packages and leave `go test` with nothing to test in /src.
#
# - RESOLVED_ARGS: an array preserving every argument boundary, with defaults
#   prepended only when no package was named. -args ends go flag parsing.
#
# The value-taking flag list covers `go test`'s common flags; extend it when a
# new value flag appears and starts consuming the next argument.
compute_go_args() {
    local arg has_packages=0 skip_next=0
    for arg in "$@"; do
        if [[ "$skip_next" -eq 1 ]]; then
            skip_next=0
            continue
        fi
        case $arg in
            -args|--args|--) break ;;
            -run|-bench|-benchtime|-blockprofile|-blockprofilerate|-cpuprofile|-memprofile|-memprofilerate|-mutexprofile|-mutexprofilefraction|-trace|-coverprofile|-covermode|-coverpkg|-cpu|-count|-timeout|-parallel|-p|-exec|-outputdir|-gcflags|-ldflags|-asmflags|-gccgoflags|-tags|-vet|-shuffle|-fuzz|-fuzztime|-fuzzminimizetime|-list|-o|-mod|-modfile|-overlay|-pkgdir|-toolexec|-buildmode|-compiler|-pgo|-test.run|-test.bench|-test.benchtime|-test.timeout|-test.count|-test.parallel|-test.cpu|-test.vet)
                skip_next=1
                ;;
            -*) ;;
            *) has_packages=1 ;;
        esac
    done
    if [[ "$has_packages" -eq 0 ]]; then
        RESOLVED_ARGS=("${CONTAINER_TEST_PKGS[@]}" "$@")
    else
        RESOLVED_ARGS=("$@")
    fi
}

# Default to the FS-touching set when no packages are named; flags-only
# invocations must keep the defaults (a bare `go test` in /src finds no Go files).
compute_go_args "$@"
set -- "${RESOLVED_ARGS[@]}"

CODEGRAPH_VERSION="$(sed -n 's/^const CodegraphVersion = "\(.*\)"$/\1/p' "$REPO_ROOT/takt/codegraph/acquire.go")"
PLUGIN_PACKAGE="$REPO_ROOT/takt/agents/opencode/assets/package.json"
BUN_VERSION="$(sed -n 's/^ *"@types\/bun": "\(.*\)",\{0,1\}$/\1/p' "$PLUGIN_PACKAGE")"
PNPM_VERSION="$(sed -n 's/^ *"packageManager": "pnpm@\(.*\)",\{0,1\}$/\1/p' "$PLUGIN_PACKAGE")"
image_cache=()
if [[ -n "${TAKT_TEST_IMAGE_CACHE:-}" ]]; then
    image_cache=(--cache-from "type=local,src=$TAKT_TEST_IMAGE_CACHE" --cache-to "type=local,dest=$TAKT_TEST_IMAGE_CACHE,mode=max")
fi
# --load: a docker-container builder keeps the image out of the daemon otherwise.
# ${arr[@]+...}: bash 3.2 (macOS) rejects an empty array under set -u.
docker buildx build --load ${image_cache[@]+"${image_cache[@]}"} -f "$REPO_ROOT/development/testing/Dockerfile" --build-arg CODEGRAPH_VERSION="$CODEGRAPH_VERSION" \
  --build-arg BUN_VERSION="${BUN_VERSION:?}" --build-arg PNPM_VERSION="${PNPM_VERSION:?}" \
  --build-arg GO_VERSION="$(awk '$1=="go"{print $2}' "$REPO_ROOT/go.mod")" \
  --build-arg NODE_VERSION="$(cat "$REPO_ROOT/.node-version")" -t "$IMAGE" "$REPO_ROOT"

echo "==> containerized test run (source copied in via tar pipe, zero host mounts)"
echo "==> packages/flags: $*"

# Extract the -coverprofile=<file> target, if any, so the container can be
# kept (instead of --rm) long enough for `docker cp` to pull the file out.
COVER_FILE=""
cover_next=0
for arg in "$@"; do
    if [[ "$cover_next" -eq 1 ]]; then
        COVER_FILE="$arg"
        cover_next=0
        continue
    fi
    case "$arg" in
        -args|--args|--) break ;;
        -coverprofile) cover_next=1 ;;
        -coverprofile=*) COVER_FILE="${arg#-coverprofile=}" ;;
        # Any other argument (another go test flag, a package path) carries no
        # coverage target, so COVER_FILE is left untouched. This arm must stay
        # a no-op: the loop scans every argument, including ordinary ones like
        # -race, so failing here would abort a normal, valid test run.
        *) ;;
    esac
done
CONTAINER_NAME="takt-test-containerized-$$"

set +e
# Only regular files and symlinks are copied (tar fails on sockets such as
# deploy/.coder/pprof), without VCS state, tool output and host dependencies.
# COPYFILE_DISABLE=1: skip macOS ._ resource forks; --no-xattrs: skip Apple xattrs
# that GNU tar in the container would warn about; node_modules: the host's
# dependencies are built for the host, the image's are the ones the container uses.
#
# When a coverage file was requested, keep the container around (drop --rm)
# so `docker cp` can pull the file out below; otherwise remove it immediately.
DOCKER_KEEP_FLAGS=(--rm)
[[ -n "$COVER_FILE" ]] && DOCKER_KEEP_FLAGS=(--name "$CONTAINER_NAME")
(cd "$REPO_ROOT" && find . \( -path ./.git -o -path ./.codegraph -o -path ./.archify -o -path ./dist -o -name node_modules \) -prune -o \( -type f -o -type l \) -print0) |
    COPYFILE_DISABLE=1 tar -C "$REPO_ROOT" --no-xattrs --null -T - -cf - |
    docker run "${DOCKER_KEEP_FLAGS[@]}" -i \
        -e HOME=/tmp/fake-home \
        "$IMAGE" /bin/sh -c '
set -e
mkdir -p '"$SRC_DIR"'
tar -x -C '"$SRC_DIR"' 2>/dev/null
cd '"$SRC_DIR"'
export GOFLAGS=-mod=readonly GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local TMPDIR=/tmp GOPATH=/go GOCACHE=/go/.cache/go-build GOMODCACHE=/go/pkg/mod
./development/testing/test-packages.sh check
go test "$@"
' go "$@"
PIPE_STATUS=("${PIPESTATUS[@]}")
set -e

STATUS=${PIPE_STATUS[2]}
for copy_status in "${PIPE_STATUS[0]}" "${PIPE_STATUS[1]}"; do
    if [[ "$copy_status" -ne 0 ]]; then
        STATUS=$copy_status
    fi
done

if [[ -n "$COVER_FILE" ]]; then
    if [[ "$STATUS" -eq 0 ]]; then
        docker cp "${CONTAINER_NAME}:${SRC_DIR}/${COVER_FILE}" "${REPO_ROOT}/${COVER_FILE}" || STATUS=1
    fi
    docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
fi

if [[ "$STATUS" -eq 0 ]]; then
    echo "$SEPARATOR"
    echo " PASS: containerized tests succeeded (exit 0)"
    echo "$SEPARATOR"
else
    echo "$SEPARATOR"
    echo " FAIL: containerized tests failed (exit $STATUS)"
    echo "$SEPARATOR"
fi
exit "$STATUS"
