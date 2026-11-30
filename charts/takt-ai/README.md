# takt-ai chart

This chart deploys one disposable OpenCode v2 web workspace with Takt AI preinstalled. Each Helm release receives its own PVC; the optional repository checkout and OpenCode/Takt writable data live on that claim. Use a distinct release name for each workspace. The default is one replica; `replicaCount` remains configurable.

OpenCode is served over HTTP with its built-in Basic Auth, always as the fixed user `opencode`. The chart implements no OIDC; placing an identity-aware gateway in front is an operator's own choice outside this chart.

## Get the chart

Every release publishes the chart, versioned in lockstep with the image it deploys (`appVersion` = `docker.io/roucru/takt-ai` tag):

```sh
# OCI (signed with cosign)
helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces

# Classic Helm repository (GitHub Pages)
helm repo add takt-ai https://rou-cru.github.io/takt-ai
helm install demo takt-ai/takt-ai --namespace takt-workspaces
```

With no image values set, the chart runs `docker.io/roucru/takt-ai:<appVersion>`.

## Prerequisites

- Kubernetes nodes on `linux/amd64` or `linux/arm64`; the image is multi-arch. Use `nodeSelector` (for example `kubernetes.io/arch: arm64`) to pin a node pool.
- A namespace for the release. The chart renders no Namespace object; create it yourself or pass `--create-namespace`.
- A default StorageClass or `persistence.storageClassName` that provisions `persistence.size`; choose a reclaim policy appropriate for disposable work.
- Gateway API `HTTPRoute` CRD and controller, only when `httpRoute.enabled=true`.
- External Secrets Operator CRDs/controller and a SecretStore or ClusterSecretStore, only when `externalSecret.enabled=true`.
- VPA CRD/controller, only when `vpa.enabled=true`.
- Optionally, a Kubernetes Secret for OpenCode server authentication. The Secret name/key are references only; secret bytes are never chart values.

## Image

Releases publish `docker.io/roucru/takt-ai` (mirrored at `ghcr.io/rou-cru/takt-ai`) for `linux/amd64` and `linux/arm64`, signed with cosign and carrying SBOM and SLSA provenance attestations. The image is built by the `workspace` target of `deploy/images/Dockerfile`; it compiles Takt AI and installs/configures OpenCode and its Takt integration during the build.

To build your own instead:

```sh
# local image for the host platform
docker buildx bake workspace --set '*.platform=' --load

# publish to your registry
WORKSPACE_TAG=registry.example/takt-ai:custom VERSION=custom \
  docker buildx bake workspace --push
```

Override `image.repository` and `image.tag`, along with `image.pullPolicy` and optionally `image.pullSecrets`. Set `image.digest` (`sha256:...`) to pin the exact image; it takes precedence over `image.tag`.

A `NetworkPolicy` is rendered by default (`networkPolicy.enabled`). It admits ingress only on the server port, from any peer unless `networkPolicy.ingressFrom` lists the allowed `NetworkPolicyPeer`s. Egress is left unrestricted, because the agent needs model providers, git remotes and package registries. Setting `networkPolicy.egress` to a list of rules enforces egress too, and an empty list (`[]`) denies all of it.

## Install, upgrade, and remove

```sh
helm install demo oci://ghcr.io/rou-cru/charts/takt-ai \
  --namespace <your-namespace> --create-namespace \
  --set server.passwordSecret.name=<your-opencode-auth-secret>
```

```sh
helm upgrade demo oci://ghcr.io/rou-cru/charts/takt-ai \
  --namespace <your-namespace> -f <your-values-file>.yaml
helm uninstall demo --namespace <your-namespace>
```

Uninstall deletes the PVC unless `persistence.retain=true`; the backing volume then follows the StorageClass reclaim policy (`Delete` or `Retain`), so verify it before hosting user data. Generic deployment helpers for the workspace image live in [deploy/workspace/](../../deploy/workspace/README.md); they are not part of this chart's install path and this guide does not use them.

## Repository checkout

When `workspace.repository.url` is omitted, the clone init container is omitted and OpenCode starts against the PVC. At startup, the image registers that directory as a project and creates one visible `Workspace` session if no unarchived session exists there; Pod restarts reuse the existing session. To clone a repository, configure URL and optional branch, tag, or commit revision:

```yaml
workspace:
  repository:
    url: https://github.com/example/project.git
    revision: main
    authSecret:
      name: private-git-credentials
      usernameKey: username
      passwordKey: token
```

The referenced Secret must exist in the release namespace and contain those keys. Do not put credentials in the repository URL or Helm values. The init container uses a temporary `GIT_ASKPASS` helper and removes it on exit; clone failure prevents the OpenCode container from starting. A restart with an already initialized `.git` checkout does not reclone or reset the user's changes. No-clone mode does not create a Git repository.

## Secrets

Create a Secret out-of-band, or set `externalSecret.enabled=true` and configure the External Secrets resource:

```yaml
externalSecret:
  enabled: true
  secretStoreRef:
    kind: ClusterSecretStore
    name: workspace-secrets
  target:
    name: demo-workspace-secrets
  data:
    - secretKey: password
      remoteRef:
        key: workspaces/demo/opencode
        property: password
server:
  passwordSecret:
    name: demo-workspace-secrets
    key: password
```

Alternatively omit chart ExternalSecret generation and reference a pre-existing Secret. Repository clone authentication and server password references are independent. Rendered Helm resources contain references and remote SecretStore keys, never remote secret payloads. OpenCode v2 always requires Basic Auth with the fixed user `opencode`. `server.passwordSecret` supplies the password as `OPENCODE_PASSWORD`; without it, the entrypoint generates one and stores it (`0600`) at `/home/takt/.local/state/takt-ai/server-password` without printing it to container logs. Either way the server and every web-terminal PTY inherit it, so `opencode --server http://localhost:4096` works from the web terminal without extra input. The HTTPRoute itself does not require a password Secret.

### Credentials the crew uses

No Secret reaches the crew's container: every process in it, specialist shells included, could read it. A Secret reference in `server.env`, `server.envFrom`, `runtime.env` or `runtime.envFrom` fails the render; `server.passwordSecret` is the one exception. The crew uses credentials such as provider keys, Git tokens or API keys through an [agentgateway](https://agentgateway.dev) sidecar, the only container that receives them. Each route binds a credential to its destination, so the crew can call it but never reads the value.

The sidecar is rendered only when `gateway.config` is set. `gateway.config` is agentgateway's own configuration, rendered as given, except that the chart keeps its admin interface off and owns the readiness address its probes check (the sidecar's `ADMIN_ADDR` and `READINESS_ADDR`, which neither `gateway.env`, `gateway.envFrom` nor `config.readinessAddr` can change), and a `ui` section, `binds` and `internal` backends are refused: all reach unauthenticated admin endpoints, and the crew shares the pod's network. Bind gateways to `127.0.0.1`; they are then reachable only from inside the pod. For example, a GitHub token reached at `http://127.0.0.1:15001`:

```yaml
gateway:
  envFrom:
    - secretRef:
        name: demo-workspace-secrets   # holds GITHUB_TOKEN
  config:
    gateways:
      default:
        bindAddress: 127.0.0.1
        port: 15001
    routes:
      - name: github
        backends:
          - host: api.github.com:443
            policies:
              backendTLS: {}
              backendAuth:
                key:
                  value: $GITHUB_TOKEN
```

Point the client at the gateway with non-sensitive values in `runtime.env`, for example the provider's base URL in OpenCode's configuration, or a Git `url.<base>.insteadOf` rewrite. Databases and other protocols that are not HTTP are not covered: agentgateway forwards TCP unchanged and does not authenticate on the client's behalf.

## Networking and sizing

`httpRoute` is disabled by default and renders only Gateway API HTTPRoute (never Ingress). Set `parentRefs`, `hostnames`, `rules`, labels, and annotations as needed by the Gateway controller. The default route rule matches `/` and forwards to the workspace Service. OpenCode v2 serves its browser UI and API from the root path; path-prefix hosting is not guaranteed by this PoC.

`vpa` is disabled by default. If enabled, configure `updatePolicy` and `resourcePolicy` for the installed VPA version. Its default update mode is `Off` to avoid replacing an active interactive workspace automatically. `priorityClassName` optionally assigns a cluster PriorityClass to the workspace Pod. CPU/memory requests and limits, pod/container security contexts, probes, ServiceAccount behavior, image, command/args, env, and node placement are configurable.

Defaults target a restricted Pod Security baseline: non-root UID/GID 10001, `RuntimeDefault` seccomp, dropped Linux capabilities (specialist shells run with VFS projection and strict environment scrubbing; process and network isolation is the pod's, so no user namespaces or relaxed `seccomp` are required), `sa-<release>` ServiceAccount names (the chart name is appended when the release name does not contain it), Gateway API v1 HTTPRoute, and External Secrets Operator v1 with a namespaced SecretStore. Override Gateway parent references, store kind/name, labels, annotations, sync metadata, and VPA policy through values. Liveness/readiness/startup probes use TCP by default so HTTP Basic Auth does not make an HTTP probe fail; setting a probe's `path` switches that probe to HTTP GET.

## Ephemeral data and cleanup

The PVC stores the checkout and all runtime writes and is unique to each Helm release. It is mounted through sibling subPaths: `workspace` at the workspace mount, `data`, `state`, and `cache` at the Takt user's XDG directories (OpenCode data, the private VFS store, the memory store under `TAKT_MEMORY_DIR`, tool caches), and `tmp` at `/tmp`. Private state therefore persists with the workspace but never lives inside the workspace tree, which the VFS requires. Uninstall deletes the PVC by default; set `persistence.retain=true` to preserve the PVC object intentionally. Even when a claim is deleted, actual backing PV deletion follows that StorageClass's reclaim policy (`Delete` or `Retain`); verify it before deploying user data. Git changes intended to survive should be pushed to the repository before deleting the workspace. S3/artifact export is outside this chart's scope.

## Verification status

CI lints and renders the chart with a placeholder digest and with defaults, then scans the rendered manifests with Checkov. A successful `helm install` or a running Pod is not evidence of a working Takt workspace.
