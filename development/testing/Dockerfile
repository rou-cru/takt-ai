# check=skip=InvalidDefaultArgInFrom
# Dedicated test runtime: Go runs the tests, and bun runs the OpenCode plugin tests that need the real CLI.
ARG NODE_VERSION
ARG GO_VERSION
ARG BUN_VERSION
FROM oven/bun:${BUN_VERSION} AS bun
FROM node:${NODE_VERSION}-trixie-slim AS node
# Real codegraph for the E2E-C tests (dead-code findings over fixture workspaces),
# at takt/codegraph.CodegraphVersion, which test-containerized.sh passes in.
ARG CODEGRAPH_VERSION
RUN npm install -g --prefix /opt/codegraph --no-fund --no-audit --loglevel=error --ignore-scripts \
      "@colbymchenry/codegraph@${CODEGRAPH_VERSION:?}"

# The plugin tests' dependencies, installed from the lockfile at the path the sources are copied to,
# so the container needs neither the host's node_modules nor an install at run time.
FROM node:${NODE_VERSION}-trixie-slim AS plugin-deps
ARG PNPM_VERSION
WORKDIR /src/takt/agents/opencode/assets
COPY takt/agents/opencode/assets/package.json takt/agents/opencode/assets/pnpm-lock.yaml takt/agents/opencode/assets/pnpm-workspace.yaml ./
COPY takt/agents/opencode/assets/patches ./patches
RUN npm install -g --no-fund --no-audit --loglevel=error "pnpm@${PNPM_VERSION:?}" && \
    pnpm install --frozen-lockfile --ignore-scripts

FROM golang:${GO_VERSION}-trixie
# deadcode's version is pinned by the module's own `tool` directive
# (go.mod) and its checksum by go.sum — no separate ARG to drift from it.
WORKDIR /tmp/takt-module
COPY go.mod go.sum ./
RUN go mod download && \
    GOBIN=/opt/tools go install golang.org/x/tools/cmd/deadcode
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
COPY --from=node /opt/codegraph /opt/codegraph
ENV PATH="/opt/codegraph/bin:/opt/tools:$PATH" TAKT_E2E_CODEGRAPH=/opt/codegraph/bin/codegraph TAKT_E2E_DEADCODE=/opt/tools/deadcode TAKT_E2E_MODEL=/opt/models CODEGRAPH_TELEMETRY=0
# development/testing/test-containerized.sh always runs this image as `runner`
# account below (no --user override), so ownership can be scoped to it
# instead of opened up to everyone.
RUN go version && node --version && bun --version && codegraph --version && \
    useradd -m -s /bin/bash runner && \
    mkdir -p /src /go /opt/models && chown -R runner:runner /src /go /opt/tools /opt/codegraph /opt/models
COPY --from=plugin-deps --chown=runner:runner /src/takt/agents/opencode/assets/node_modules /src/takt/agents/opencode/assets/node_modules
USER runner
