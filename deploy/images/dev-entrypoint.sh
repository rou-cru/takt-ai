#!/usr/bin/env bash
set -Eeuo pipefail

# `setup image` runs at build time and does not start the memory service, so the
# store is created here on first start, as workspace-entrypoint does.
takt-ai memory start --init

exec first-use-entrypoint "$@"
