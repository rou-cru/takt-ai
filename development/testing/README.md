# Test runners

- `make test-packages` compares `go list ./...` with the exact host/container
  package lists in `development/testing/test-packages.sh`. New, removed, or duplicated
  packages fail the check. Classify new packages explicitly; do not add wildcard
  patterns that would silently put future integration tests on the host.
- `make test-host` checks classification before running host-safe tests. This is
  also the default `make` target. Tests that execute external binaries or mutate
  real user state belong in the container list, including tests that run a fake tool
  on PATH or build and run a binary.
- `make test-containerized` copies source through stdin into a disposable Go +
  Node 26 + bun container whose plugin dependencies come from the image, not the host. No host bind mounts or Docker volumes are mounted; all
  module and build caches are disposable. Classification is checked inside the
  container (no host Go required).
  Images use the Docker daemon's native architecture rather than forcing amd64.
- `development/testing/test-containerized.sh [go test flags and packages...]` preserves
  argument boundaries. Flags-only invocations retain the container package list;
  explicit packages replace it. Values after `-args` are forwarded to the test
  binary, not interpreted as packages. Common value-taking Go flags support both
  `-flag value` and `-flag=value`; use the latter for newly added Go flags.
  A relative `-coverprofile 'coverage file.out'` or `-coverprofile=file.out` is
  copied back to the repository only after success, then the container is removed.
