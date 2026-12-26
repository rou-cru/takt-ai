# syntax=docker/dockerfile:1
# check=skip=InvalidDefaultArgInFrom
ARG GO_VERSION
ARG NODE_VERSION
FROM golang:${GO_VERSION}-trixie AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/takt-ai ./takt/cli

# Node stays in the runtime: `takt-ai setup install` provisions CodeGraph via npm.
FROM node:${NODE_VERSION}-trixie-slim
# Takt requires the OpenCode v2 API (`opencode api`); install the release
# pinned in deploy/images/install-opencode.sh, as deploy/images/Dockerfile does.
RUN apt-get update && apt-get install -y --no-install-recommends bash ca-certificates curl jq && \
    rm -rf /var/lib/apt/lists/* && \
    useradd -m -s /bin/bash runner
COPY --from=builder /usr/local/bin/takt-ai /usr/local/bin/takt-ai
COPY development/testing/e2e/setup_test.sh /usr/local/bin/setup-test
COPY --chmod=0755 deploy/images/install-opencode.sh /usr/local/bin/install-opencode
USER runner
WORKDIR /home/runner
ENV PATH="/home/runner/.opencode/bin:${PATH}"
RUN install-opencode
ENTRYPOINT ["/bin/bash", "/usr/local/bin/setup-test"]
