# takt-ai workspace image

Disposable, ready-to-use [Takt AI](https://github.com/rou-cru/takt-ai) + OpenCode v2 workspace. It serves the OpenCode web UI and API on port `4096` and bootstraps a `Workspace` session for `/workspace`.

- Platforms: `linux/amd64`, `linux/arm64`
- Tags: `X.Y.Z`, `X.Y`, `latest`, `sha-<commit>` (mirrored at `ghcr.io/rou-cru/takt-ai`)
- Runs as the non-root user `takt` (UID/GID 10001)

## Scope of this directory

This README documents the workspace image, which is a generic product artifact.

`namespace.yaml` declares the `takt-workspaces` namespace with restricted Pod Security labels; it is the sole owner of the namespace. Neither it nor the chart names a cluster, account, domain, or any other environment-specific value. Create the namespace, then use standard Helm commands:

```sh
kubectl apply -f deploy/workspace/namespace.yaml
helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces
helm upgrade demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces -f <your-values-file>.yaml
helm uninstall demo --namespace takt-workspaces
```

The Helm chart, documented in [charts/takt-ai/README.md](../../charts/takt-ai/README.md), owns the release manifests.

## Run

```sh
docker run --rm -p 4096:4096 \
  -e OPENCODE_PASSWORD=change-me \
  -e ANTHROPIC_API_KEY \
  -v "$PWD:/workspace" \
  roucru/takt-ai:latest
```

OpenCode v2 always requires Basic Auth as user `opencode`. Without `OPENCODE_PASSWORD`, the entrypoint generates a password and writes it (`0600`) to `$TAKT_STATE_DIR/server-password` (default `$XDG_STATE_HOME/takt-ai/server-password`), never printing it to container logs. Read it with `docker exec <container> cat /home/takt/.local/state/takt-ai/server-password`.

| Variable | Default | Purpose |
| --- | --- | --- |
| `OPENCODE_PASSWORD` | random | Basic Auth password for the server and web terminals |
| `TAKT_WORKSPACE_DIR` | `/workspace` | Project directory the session opens |
| `TAKT_OPENCODE_PORT` | `4096` | Server port |

On Kubernetes, use the Helm chart: `helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces` after creating the namespace above.

## Infrastructure access

Specialist shells point kubectl, helm, gcloud, aws, az, docker and pulumi at an empty credential location, and the credential directories under the home are sensitive paths. The crew therefore reaches infrastructure only through a gateway that holds the identity: on Kubernetes, the chart's gateway sidecar (`gateway.identity`); elsewhere, an [agentgateway](https://agentgateway.dev) you run with that identity and expose to the crew as a loopback route. The IAM or RBAC you grant that identity is what the crew may do.

## Verify

```sh
cosign verify roucru/takt-ai:<version> \
  --certificate-identity-regexp '^https://github.com/rou-cru/takt-ai/.github/workflows/release.yml@' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
docker buildx imagetools inspect roucru/takt-ai:<version> --format '{{ json .SBOM }}'
docker buildx imagetools inspect roucru/takt-ai:<version> --format '{{ json .Provenance }}'
```

License: AGPL-3.0-or-later.
