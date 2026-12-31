# syntax=docker/dockerfile:1
# check=skip=InvalidDefaultArgInFrom
# Shared multi-stage build for takt-ai's Docker images:
#   - `workspace`: disposable OpenCode+takt-ai runtime for Kubernetes (and
#     plain `docker run`), onboarding baked in, published as roucru/takt-ai.
#   - `dev`: same toolchain, interactive shell instead of a server, meant to
#     `docker run -it -v $PWD:/workspace ...` and just start working;
#     built locally (compose.yml, `docker buildx bake dev`), not published.
# Both share the `toolchain` stage below, so a bake invocation that builds
# both targets together (`docker buildx bake workspace dev`) only pays for
# the OS/language toolchain once.
#
# The builder runs on the target platform on purpose: its Go toolchain is
# copied into later stages, so it must match the target architecture.
# Release CI builds each architecture on a native runner.

ARG GO_VERSION
FROM golang:${GO_VERSION}-trixie AS builder
# GO_VERSION and NODE_VERSION come from go.mod and .node-version; every build
# passes them. Dev tool pins live in development/quality/go.mod.
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/takt-ai ./takt/cli
# Go quality/docs tools, built once here while network and toolchain exist;
# later stages only copy binaries (versions pinned by go.sum, can't float).
RUN GOBIN=/out/tools go install github.com/princjef/gomarkdoc/cmd/gomarkdoc
WORKDIR /src/development/quality
RUN GOBIN=/out/tools go install tool

FROM ubuntu:26.04 AS toolchain
# Shared OS/language toolchain for both final images below: Go (compiler +
# quality/docs tools), Python (uv + ruff + pytest + pdoc + mypy + bandit +
# radon), Node (pnpm + vitest + eslint + prettier + typedoc + playwright), and
# make. No OpenCode and no final user or entrypoint here — those are
# stage-specific, added by `workspace`/`dev`.
ARG PYTHON_VERSION=3.15.3
ARG NODE_VERSION
ENV LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    COLORTERM=truecolor \
    UV_TOOL_BIN_DIR=/usr/local/bin \
    UV_TOOL_DIR=/usr/local/share/uv/tools \
    UV_PYTHON_INSTALL_DIR=/usr/local/share/uv/python \
    PLAYWRIGHT_BROWSERS_PATH=/opt/ms-playwright \
    NODE_PATH=/usr/lib/node_modules \
    PLAYWRIGHT_MODULE=/usr/lib/node_modules/playwright/index.mjs \
    PATH="/usr/local/go/bin:${PATH}"
# Pinned by digest so image builds are reproducible; bump deliberately.
COPY --from=ghcr.io/astral-sh/uv:0.14.0@sha256:63f073253f2826c7776cfd6072c08003422c4ada0ed87c7edc734ad2358f2c7f /uv /uvx /bin/
COPY --from=builder /usr/local/go /usr/local/go
COPY --from=builder /out/tools/ /usr/local/bin/
RUN set -eux; \
    apt-get update; \
    # The base image's tag floats, so packages it already ships (glibc) need an
    # explicit upgrade to pick up security fixes published after its build.
    apt-get upgrade -y --no-install-recommends; \
    apt-get install -y --no-install-recommends \
      ca-certificates curl fd-find fonts-dejavu-core fonts-liberation git gnupg \
      jq less make openssh-client ripgrep tar tzdata unzip; \
    # Register the NodeSource apt repo via NodeSource's own documented
    # manual steps (GPG-signed key + apt source) instead of piping their
    # setup script to bash: apt then verifies every nodejs package signature
    # against this key before installing anything, so no unverified remote
    # script ever runs as root (docker:S8482).
    mkdir -p /usr/share/keyrings; \
    curl -fsSL --proto '=https' --tlsv1.2 https://deb.nodesource.com/gpgkey/nodesource-repo.gpg.key \
      | gpg --dearmor -o /usr/share/keyrings/nodesource.gpg; \
    chmod 644 /usr/share/keyrings/nodesource.gpg; \
    printf '%s\n' \
      'Types: deb' \
      "URIs: https://deb.nodesource.com/node_${NODE_VERSION%%.*}.x" \
      'Suites: nodistro' \
      'Components: main' \
      "Architectures: $(dpkg --print-architecture)" \
      'Signed-By: /usr/share/keyrings/nodesource.gpg' \
      > /etc/apt/sources.list.d/nodesource.sources; \
    apt-get update; \
    apt-get install -y --no-install-recommends "nodejs=${NODE_VERSION}-1nodesource1"; \
    uv python install "${PYTHON_VERSION}"; \
    py="$(uv python find "${PYTHON_VERSION}")"; \
    ln -sf "${py}" /usr/local/bin/python"${PYTHON_VERSION%.*}"; \
    ln -sf "${py}" /usr/local/bin/python3; \
    ln -sf "${py}" /usr/local/bin/python; \
    # ruff covers lint+format; pytest+pytest-cov covers UT+coverage;
    # pdoc generates docs from docstrings.
    uv tool install --python "${py}" ruff==0.17.8 --no-build; \
    uv tool install --python "${py}" pytest==9.2.0 --with pytest-cov==7.1.0 --no-build; \
    uv tool install --python "${py}" pdoc==16.0.0 --no-build; \
    uv tool install --python "${py}" mypy==2.5.0 --no-build; \
    uv tool install --python "${py}" bandit==1.9.4 --no-build; \
    uv tool install --python "${py}" radon==6.0.1 --no-build; \
    # npm owns the globals so no PNPM_HOME perms to manage; pnpm stays for
    # projects. typedoc generates docs from TSDoc comments. npm updates itself
    # first: the copy bundled with Node lags behind its own dependency fixes.
    npm install -g --no-fund --no-audit --ignore-scripts npm@12.2.3; \
    npm install -g --no-fund --no-audit --ignore-scripts \
      pnpm@12.31.0 vitest@5.1.2 @vitest/coverage-v8@5.1.2 eslint@10.17.0 \
      prettier@3.10.3 typedoc@0.28.20 playwright@1.66.1; \
    # Pre-install Chromium and its Ubuntu deps into PLAYWRIGHT_BROWSERS_PATH
    # before apt lists are purged, and ensure non-root stages can traverse and
    # execute the binaries.
    playwright install --with-deps chromium; \
    chmod -R a+rX /opt/ms-playwright; \
    mkdir -p /etc/fonts; \
    printf '%s\n' \
      '<?xml version="1.0"?>' \
      '<!DOCTYPE fontconfig SYSTEM "urn:fontconfig:fonts.dtd">' \
      '<fontconfig>' \
      '  <alias><family>sans-serif</family><prefer><family>Liberation Sans</family><family>DejaVu Sans</family></prefer></alias>' \
      '  <alias><family>system-ui</family><prefer><family>Liberation Sans</family><family>DejaVu Sans</family></prefer></alias>' \
      '</fontconfig>' \
      > /etc/fonts/local.conf; \
    if command -v fc-cache >/dev/null 2>&1; then fc-cache -f; fi; \
    rm -rf /var/lib/apt/lists/* /root/.npm /root/.cache; \
    ln -s "$(command -v fdfind)" /usr/local/bin/fd; \
    make --version; \
    python --version; \
    uv --version; \
    ruff --version; \
    pytest --version; \
    pdoc --version; \
    mypy --version; \
    bandit --version; \
    radon --version; \
    node --version; \
    pnpm --version; \
    vitest --version; \
    eslint --version; \
    prettier --version; \
    typedoc --version; \
    playwright --version; \
    # gofmt/go vet/go test ship with Go; the rest are pinned above
    go version; \
    gocyclo -h 2>&1 | head -1; \
    deadcode -h 2>&1 | head -1; \
    gofumpt -h 2>&1 | head -1; \
    goimports -h 2>&1 | head -1; \
    golangci-lint version; \
    gomarkdoc -h 2>&1 | head -1
COPY --from=builder /out/takt-ai /usr/local/bin/takt-ai
# Installs the OpenCode release pinned in that script (its single home).
COPY --chmod=0755 deploy/images/install-opencode.sh /usr/local/bin/install-opencode

# ---------------------------------------------------------------------------
# workspace: disposable Kubernetes/`docker run` runtime, OpenCode served as a
# daemon, onboarding (config/plugins/skills/MCP deps) baked in at build time.
# ---------------------------------------------------------------------------
FROM toolchain AS workspace
LABEL org.opencontainers.image.source="https://github.com/rou-cru/takt-ai" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.vendor="Takt AI Contributors" \
      org.opencontainers.image.title="takt-ai" \
      org.opencontainers.image.description="Prepared Takt AI + OpenCode v2 workspace runtime"
ENV PATH="/usr/local/go/bin:/home/takt/.opencode/bin:/home/takt/.local/bin:/home/takt/.takt-ai/bin:/home/takt/.takt-ai/codegraph/node_modules/.bin:${PATH}"
# The memory store lives on the persisted XDG data mount of chart workspaces;
# setup image renders the crew configuration against the same path.
ENV TAKT_MEMORY_DIR=/home/takt/.local/share/takt-ai/memory
RUN useradd --create-home --uid 10001 --shell /bin/bash takt; \
    install -d -o takt -g takt \
      /workspace \
      /home/takt/.local/share /home/takt/.local/state \
      /home/takt/.cache /home/takt/.config /home/takt/.takt-ai
COPY --chmod=0755 deploy/images/workspace-entrypoint.sh /usr/local/bin/workspace-entrypoint
USER takt
WORKDIR /home/takt

# Install one explicitly pinned OpenCode v2 version at build time (no runtime
# installer/download is required when a workspace Pod starts), then bake the
# managed OpenCode config, plugins, skills, and MCP dependencies into the
# image directly (image mode uses the normal installer without requiring a
# running OpenCode server during the build).
RUN set -eux; \
    install-opencode; \
    takt-ai version; \
    takt-ai setup default-request | takt-ai setup image --root /home/takt --yes --json

WORKDIR /workspace
EXPOSE 4096
ENTRYPOINT ["workspace-entrypoint"]

# ---------------------------------------------------------------------------
# first-use: clean interactive image for testing onboarding from scratch.
# Same toolchain and OpenCode v2 binary as `dev`, without running `takt-ai setup image`.
# ---------------------------------------------------------------------------
FROM toolchain AS first-use
LABEL org.opencontainers.image.source="https://github.com/rou-cru/takt-ai" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.vendor="Takt AI Contributors" \
      org.opencontainers.image.title="takt-ai (first-use)" \
      org.opencontainers.image.description="Clean Takt AI + OpenCode v2 runtime for first-use testing"
ARG DEV_UID=1000
ARG DEV_GID=1000
ENV PATH="/usr/local/go/bin:/home/dev/.opencode/bin:/home/dev/.local/bin:/home/dev/.takt-ai/bin:/home/dev/.takt-ai/codegraph/node_modules/.bin:${PATH}"
# ubuntu:26.04 ships its own uid/gid 1000 `ubuntu` user. A duplicate (-o) uid
# leaves `getpwuid(1000)` ambiguous: $HOME resolves to whichever account
# comes first in /etc/passwd, which is `ubuntu`, not `dev` — silently
# breaking every ~-relative path (including where the OpenCode installer
# below writes its binary). Free the uid/gid first instead of duplicating it.
RUN if getent passwd "${DEV_UID}" >/dev/null; then \
      userdel -r "$(getent passwd "${DEV_UID}" | cut -d: -f1)" 2>/dev/null || true; \
    fi; \
    if getent group "${DEV_GID}" >/dev/null; then \
      groupdel "$(getent group "${DEV_GID}" | cut -d: -f1)" 2>/dev/null || true; \
    fi; \
    groupadd -g "${DEV_GID}" dev; \
    useradd -m -s /bin/bash -u "${DEV_UID}" -g "${DEV_GID}" dev; \
    install -d -o dev -g dev /workspace
COPY --chmod=0755 deploy/images/first-use-entrypoint.sh /usr/local/bin/first-use-entrypoint
USER dev
WORKDIR /home/dev

RUN set -eux; \
    install-opencode; \
    takt-ai version

WORKDIR /workspace
ENTRYPOINT ["first-use-entrypoint"]

# ---------------------------------------------------------------------------
# dev: general-purpose interactive image. Same onboarding as `workspace`, but
# an interactive shell instead of a server — built locally with
# `docker buildx bake dev` and run with `make dev`; log in or set a provider
# key, and work. Builds leave DEV_UID/DEV_GID at their default (1000); a
# local `docker buildx bake dev` (e.g. via compose, for takt-ai contributors)
# can still override them at build time to match the host uid exactly. A
# built image can instead match a host uid at run time with `docker run --user $(id -u):$(id -g)`.
# ---------------------------------------------------------------------------
FROM first-use AS dev
LABEL org.opencontainers.image.source="https://github.com/rou-cru/takt-ai" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.vendor="Takt AI Contributors" \
      org.opencontainers.image.title="takt-ai (dev)" \
      org.opencontainers.image.description="Takt AI + OpenCode v2, ready for interactive Go/TS/Python work"
COPY --chmod=0755 deploy/images/dev-entrypoint.sh /usr/local/bin/dev-entrypoint
WORKDIR /home/dev

RUN set -eux; \
    takt-ai setup default-request | takt-ai setup image --root /home/dev --yes --json

WORKDIR /workspace
# Image mode does not start the memory service; it starts here, as in `workspace`.
ENTRYPOINT ["dev-entrypoint"]
