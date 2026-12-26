# Bake targets for the product images (deploy/images/Dockerfile, targets
# `workspace` and `dev`). The OpenCode release every image installs is pinned
# in deploy/images/install-opencode.sh.
variable "GO_VERSION" {}
variable "NODE_VERSION" {}
variable "VERSION" {
  default = "dev"
}

# Local defaults; override with `--set <target>.tags=...` to push elsewhere.
variable "WORKSPACE_TAG" {
  default = "roucru/takt-ai:workspace-local"
}
variable "DEV_TAG" {
  default = "roucru/takt-ai:dev"
}
variable "DEV_UID" {
  default = "1000"
}
variable "DEV_GID" {
  default = "1000"
}

# The published runtime, docker.io/roucru/takt-ai (+ ghcr.io/rou-cru/takt-ai).
# The release workflow builds this stage directly on a native runner per
# platform (the builder stage is target-arch); this target is the local
# equivalent.
target "workspace" {
  context    = "."
  dockerfile = "deploy/images/Dockerfile"
  target     = "workspace"
  platforms  = ["linux/amd64", "linux/arm64"]
  tags       = ["${WORKSPACE_TAG}"]
  args = {
    GO_VERSION       = "${GO_VERSION}"
    NODE_VERSION     = "${NODE_VERSION}"
    VERSION          = "${VERSION}"
  }
}

# Local interactive image (not published; compose.yml builds the same stage):
# same toolchain as `workspace`, interactive shell instead of a server.
target "dev" {
  context    = "."
  dockerfile = "deploy/images/Dockerfile"
  target     = "dev"
  platforms  = ["linux/amd64", "linux/arm64"]
  tags       = ["${DEV_TAG}"]
  args = {
    GO_VERSION       = "${GO_VERSION}"
    NODE_VERSION     = "${NODE_VERSION}"
    VERSION          = "${VERSION}"
    DEV_UID          = "${DEV_UID}"
    DEV_GID          = "${DEV_GID}"
  }
}
