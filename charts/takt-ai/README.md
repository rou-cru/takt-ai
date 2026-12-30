# takt-ai chart

This chart deploys one disposable OpenCode v2 web workspace with Takt AI preinstalled. Each Helm release receives its own PVC; the optional repository checkout and OpenCode/Takt writable data live on that claim. Use a distinct release name for each workspace. The chart runs exactly one replica, because the claim is ReadWriteOnce and one workspace serves one pod.

OpenCode is served over HTTP with its built-in Basic Auth, always as the fixed user `opencode`. The chart implements no OIDC; placing an identity-aware gateway in front is an operator's own choice outside this chart.

## Get the chart

Every release publishes the chart, versioned in lockstep with the image it deploys (`appVersion` = `docker.io/roucru/takt-ai` tag):

Create the namespace first. `deploy/workspace/namespace.yaml` is the sole owner of the `takt-workspaces` namespace and its restricted Pod Security labels, and the chart renders no Namespace object; do not use `--create-namespace`, which would create it without those labels. To use another namespace, create it yourself with the same labels.

```sh
kubectl apply -f https://raw.githubusercontent.com/rou-cru/takt-ai/main/deploy/workspace/namespace.yaml

# OCI (signed with cosign)
helm install demo oci://ghcr.io/rou-cru/charts/takt-ai --namespace takt-workspaces

# Classic Helm repository (GitHub Pages)
helm repo add takt-ai https://rou-cru.github.io/takt-ai
helm install demo takt-ai/takt-ai --namespace takt-workspaces
```

With no image values set, the chart runs `docker.io/roucru/takt-ai:<appVersion>`.

## Prerequisites

- Kubernetes nodes on `linux/amd64` or `linux/arm64`; the image is multi-arch. Use `nodeSelector` (for example `kubernetes.io/arch: arm64`) to pin a node pool.
- A namespace for the release, created as described in [Get the chart](#get-the-chart).
- Nodes whose Linux kernel is 6.2 or newer with the Landlock LSM enabled (ABI 3 or newer). Specialist shell confinement uses Landlock and has no fallback; on a node without it the shells are refused. The Pod needs no root or user namespaces for it.
- A default StorageClass or `persistence.storageClassName` that provisions `persistence.size`; choose a reclaim policy appropriate for disposable work.
- Gateway API `HTTPRoute` CRD and controller, only when `httpRoute.enabled=true`.
- External Secrets Operator CRDs/controller and a SecretStore or ClusterSecretStore, only when `externalSecret.enabled=true`.
- VPA CRD/controller, only when `vpa.enabled=true`.
- Optionally, a Kubernetes Secret for OpenCode server authentication. The Secret name/key are references only; secret bytes are never chart values.

## Image

Releases publish `docker.io/roucru/takt-ai` (mirrored at `ghcr.io/rou-cru/takt-ai`) for `linux/amd64` and `linux/arm64`, signed with cosign and carrying SBOM and SLSA provenance attestations. The image is built by the `workspace` target of `deploy/images/Dockerfile`; it compiles Takt AI and installs/configures OpenCode and its Takt integration during the build.

To build your own instead:

```sh
export GO_VERSION="$(awk '$1=="go"{print $2}' go.mod)" NODE_VERSION="$(cat .node-version)"

# local image for the host platform
docker buildx bake workspace --set '*.platform=' --load

# publish to your registry
WORKSPACE_TAG=registry.example/takt-ai:custom VERSION=custom \
  docker buildx bake workspace --push
```

Override `image.repository` and `image.tag`, along with `image.pullPolicy` and optionally `image.pullSecrets`. Set `image.digest` (`sha256:...`) to pin the exact image; it takes precedence over `image.tag`.

## Network policies

A `NetworkPolicy` is rendered by default (`networkPolicy.enabled`). It admits ingress only on the server port, from any peer unless `networkPolicy.ingressFrom` lists the allowed `NetworkPolicyPeer`s. Egress is left unrestricted, because the agent needs model providers, git remotes and package registries. Setting `networkPolicy.egress` to a list of rules enforces egress too, and an empty list (`[]`) denies all of it, DNS included. When you deny all egress, add explicit allow rules for DNS and every provider you use, for example:

```yaml
networkPolicy:
  egress:
    - to:
        - namespaceSelector: {}
      ports:
        - {protocol: UDP, port: 53}
        - {protocol: TCP, port: 53}
    - to:
        - ipBlock: {cidr: 203.0.113.0/24}
      ports:
        - {protocol: TCP, port: 443}
```

`ciliumNetworkPolicy` is an optional, opt-in `CiliumNetworkPolicy`. It is disabled by default; when you set `ciliumNetworkPolicy.enabled=true` you must supply a non-empty `spec`. The chart writes `apiVersion` (default `cilium.io/v2`), fills `endpointSelector` with the release selector labels when the spec omits it, applies `labels` and `annotations`, and renders the spec verbatim otherwise. The chart prescribes no rules of its own beyond the release selector, and installs no CNI or Cilium CRD. It can render alongside the standard `NetworkPolicy` or instead of it; enforcement under Cilium depends on the cluster.

`extraObjects` renders additional manifests with the release, each through `tpl`, so they can use the chart's helpers (`{{ include "takt-ai.selectorLabels" . }}`, `{{ .Release.Namespace }}`). Use it for a policy your platform provides that the chart does not model, for example an Istio `AuthorizationPolicy` or a Calico `NetworkPolicy`.

The chart serves plain HTTP on its Service. TLS terminates at the operator's Gateway layer: configure certificates and HTTPS on the Gateway that fronts the `HTTPRoute`, not in the chart.

## Install, upgrade, and remove

```sh
kubectl apply -f https://raw.githubusercontent.com/rou-cru/takt-ai/main/deploy/workspace/namespace.yaml
helm install demo oci://ghcr.io/rou-cru/charts/takt-ai \
  --namespace takt-workspaces \
  --set server.passwordSecret.name=<your-opencode-auth-secret>
```

```sh
helm upgrade demo oci://ghcr.io/rou-cru/charts/takt-ai \
  --namespace takt-workspaces -f <your-values-file>.yaml
helm uninstall demo --namespace takt-workspaces
```

The `helm` commands are not bound to a directory; run them from anywhere. The `kubectl apply` path is relative to your checkout.

Uninstall deletes the PVC unless `persistence.retain=true`; the backing volume then follows the StorageClass reclaim policy (`Delete` or `Retain`), so verify it before hosting user data. The workspace image and its Kubernetes prerequisites are documented in [deploy/workspace/](../../deploy/workspace/README.md).

## Approvals

`approvals` sets how the crew takes the consents its plugins ask for, such as a global memory write or a consolidation over a failed verification. `autonomous`, the default, grants them up front: the workspace loads the config layer Takt renders at `~/.config/opencode/takt/autonomous.json` as `OPENCODE_CONFIG`, so the crew runs without asking. `guided` asks the user for each one in OpenCode's permission prompt. Either way an approval the user saves in OpenCode still applies.

`boundary` sets the sensitive-path boundary. `sandbox`, the default, delegates workspace `*.env` and `*.key` rules to the pod while credential stores stay protected; `host` enforces Takt's workspace sensitive-path rules. Together with `approvals`, the entrypoint selects the corresponding overlay under `~/.config/opencode/takt/` as `OPENCODE_CONFIG` (`autonomous-sandbox.json`, `autonomous.json`, or `sandbox.json`).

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

The referenced Secret must exist in the release namespace and contain those keys. Do not put credentials in the repository URL or Helm values. The init container uses a temporary `GIT_ASKPASS` helper and removes it on exit; clone failure prevents the OpenCode container from starting. A restart with an already initialized `.git` checkout does not reclone or reset the user's changes. No-clone mode does not create a Git repository. The clone container defaults to `workspace.repository.cloneImage` `alpine/git:2.47.2` with requests `cpu 50m`, `memory 64Mi`, `ephemeral-storage 64Mi` and limits `memory 256Mi`, `ephemeral-storage 256Mi`; set `cloneImageDigest` to pin the image, or override `workspace.repository.resources` entirely.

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

With `externalSecret.enabled=true` and no `server.passwordSecret.name`, the Deployment reads the password from the ExternalSecret target under `server.passwordSecret.key`, so that Secret must hold the key; the chart generates no password in this case. Alternatively omit chart ExternalSecret generation and reference a pre-existing Secret. Repository clone authentication and server password references are independent. Rendered Helm resources contain references and remote SecretStore keys, never remote secret payloads. OpenCode v2 always requires Basic Auth with the fixed user `opencode`. `server.passwordSecret` supplies the password as `OPENCODE_PASSWORD`; without it, the entrypoint generates one and stores it (`0600`) at `/home/takt/.local/state/takt-ai/server-password` without printing it to container logs. Either way the server and every web-terminal PTY inherit it, so `opencode --server http://localhost:$TAKT_OPENCODE_PORT` works from the web terminal without extra input (`port`, 4096 by default). A paired device stays signed in until that password changes: to revoke paired devices, rotate the referenced Secret, or delete `server-password` when the password is generated, then restart the Pod. When an ExternalSecret manages the Secret, rotate the upstream value and wait for the Secret to update before the restart, since a refresh would bring the old password back. The HTTPRoute itself does not require a password Secret.

### Credentials the crew uses

No Secret reaches the crew's container: every process in it, specialist shells included, could read it. A Secret reference in `server.env`, `server.envFrom`, `runtime.env` or `runtime.envFrom` fails the render; `server.passwordSecret` is the one exception. The crew uses credentials such as provider keys, Git tokens or API keys through an [agentgateway](https://agentgateway.dev) sidecar, the only container that receives them. Each route binds a credential to its destination, so the crew can call it but never reads the value.

The sidecar and its ConfigMap render when `gateway.config` or `gateway.providers` is non-empty. The chart keeps the sidecar's admin interface off and owns the readiness address its probes check (the sidecar's `ADMIN_ADDR` and `READINESS_ADDR`, which neither `gateway.env`, `gateway.envFrom` nor `config.readinessAddr` can change). A `ui` section, `binds` and `internal` backends are refused: all reach unauthenticated admin endpoints, and the crew shares the pod's network. Bind gateways to `127.0.0.1`; they are then reachable only from inside the pod.

#### Provider quickstart

`gateway.providers` turns one values block per provider into a loopback gateway, a route bound to the upstream, the backend authentication, the sidecar credential environment, and optional client base-URL environment variables (`clientEnv` sets `http://127.0.0.1:<port>`). For OpenAI-compatible SDKs that expect a `/v1` base URL and a non-empty `OPENAI_API_KEY` client variable, set those non-secret values in `runtime.env` (the gateway replaces the `Authorization` header with the Secret):

```yaml
runtime:
  env:
    - name: OPENAI_BASE_URL
      value: http://127.0.0.1:15010/v1
    - name: OPENAI_API_KEY
      value: gateway-managed   # non-secret placeholder; the gateway injects the real key
gateway:
  providers:
    - name: openai
      port: 15010
      upstream: api.openai.com:443
      tls: true
      credential:
        secretName: workspace-provider-keys   # Secret in the release namespace; holds the key only
        key: openai-api-key
        env: OPENAI_API_KEY
```

This renders a gateway `openai` bound to `127.0.0.1:15010` and one route `openai` forwarding to `api.openai.com:443` with `backendTLS: {}` and `backendAuth.key.value` `$OPENAI_API_KEY`. The gateway sidecar receives `OPENAI_API_KEY` from a `secretKeyRef`; the crew receives only the non-secret `runtime.env` entries (`OPENAI_BASE_URL=http://127.0.0.1:15010/v1` and placeholder `OPENAI_API_KEY=gateway-managed`), never the real key. Use `clientEnv` directly when the client expects a bare origin such as `AWS_ENDPOINT_URL_S3` below. The Secret value never appears in values or rendered manifests.

Each provider needs a unique `name` (a DNS-1123 label) and `port` (1-65535, not the Service port, not `15021`, and not colliding with another provider or a raw `gateway.config` gateway), and an `upstream` of `host[:port]`. Add `tls: true` when the upstream speaks HTTPS.

`credential` also accepts `header` (default `Authorization`) and `prefix` (default `"Bearer "`). For a bare `x-api-key` header, set `header: x-api-key` and `prefix: ""`. For a destination that authenticates with SigV4 instead of a static key, use a raw `auth` passthrough, which is mutually exclusive with `credential`:

```yaml
gateway:
  providers:
    - name: s3
      port: 15020
      upstream: s3.amazonaws.com:443
      tls: true
      clientEnv: [AWS_ENDPOINT_URL_S3]
      auth:
        aws:
          region: us-east-1
          serviceName: s3
```

A provider with neither `credential` nor `auth` renders an unauthenticated route.

#### Raw gateway configuration

`gateway.config` remains available for the agentgateway dialect directly; `gateway.providers` is merged into it, and the guards run on the merged map. For example, a GitHub token reached at `http://127.0.0.1:15001`:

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

## Workload identity

`gateway.identity` exposes two orthogonal gateway-only controls: cloud IAM federation (`gateway.identity.mode`) and projected Kubernetes OIDC ServiceAccount tokens (`gateway.identity.tokens`). Neither reaches `opencode`, `clone-workspace`, or `extraInitContainers`. The crew calls a provider's loopback route with an unsigned client, and the sidecar authenticates each request for that route's destination, for example `aws --endpoint-url http://127.0.0.1:<port> --no-sign-request s3 cp ...` behind a provider with `auth.aws: {}`. What the crew can do is what the IAM or RBAC you grant this identity allows: the chart does not filter operations that the identity is permitted to perform. Any `mode` other than `none`, or any `tokens` entry, requires the gateway sidecar. A `serviceAccount.annotations` entry for `eks.amazonaws.com/role-arn` or `iam.gke.io/gcp-service-account` fails the render in every mode, because it would reach every container in the pod.

| Mode | What the chart renders | What you configure outside the chart |
|---|---|---|
| `none` | No cloud IAM federation. | Nothing. |
| `eks` | The pod annotation `eks.amazonaws.com/skip-containers: "opencode,clone-workspace"`, extended with every `extraInitContainers` name, so the EKS Pod Identity webhook injects credentials into the gateway only. With `eks.roleArn` set, the chart also annotates the ServiceAccount it creates (IRSA). | IRSA: an IAM role whose trust policy admits the cluster's OIDC provider and `system:serviceaccount:<namespace>:<serviceaccount>`. Pod Identity: leave `roleArn` empty and create the association for the ServiceAccount. `roleArn` requires `serviceAccount.create`; with an existing ServiceAccount, use Pod Identity. |
| `gke` | A ServiceAccount token projected into the gateway only, with audience `https://iam.googleapis.com/<workloadIdentityProvider>`, plus an `external_account` credential configuration that the gateway reads through `GOOGLE_APPLICATION_CREDENTIALS`. | A **dedicated** Workload Identity Federation pool and OIDC provider that trust the cluster issuer (`kubectl get --raw /.well-known/openid-configuration`). Grant IAM to that pool's principal, or to `gke.serviceAccountEmail`, which the gateway impersonates. Do not grant IAM to `PROJECT.svc.id.goog` principals: the GKE metadata server serves that identity to every container in the pod. |

### Projected OIDC tokens

`gateway.identity.tokens` projects one or more audience-isolated Kubernetes ServiceAccount tokens read-only into the `gateway` container only, at `/var/run/secrets/takt-ai/tokens/<name>`. It is orthogonal to `gateway.identity.mode`, so you can use it with `mode: none` for OIDC-only clusters or alongside `eks` or `gke`.

```yaml
gateway:
  identity:
    tokens:
      - name: vault
        audience: https://vault.example.internal
        expirationSeconds: 3600
```

Each entry accepts `name` (required, unique DNS-1123 label, max 63 characters), `audience` (required, non-empty string), and `expirationSeconds` (optional, default 3600, minimum 600). The kubelet rotates each token; configure the relying party to trust the cluster issuer and reference the token in an `agentgateway` route as `backendAuth: {key: {value: {file: /var/run/secrets/takt-ai/tokens/<name>}}}`. The gateway reloads the file when it rotates, and changes to `eks.roleArn` or `gateway.identity.tokens` roll the pod through the `checksum/gateway-identity` annotation.

`expirationSeconds` sets a projected token's lifetime (default 3600, minimum 600). A direct cloud SDK inside the crew's container is not supported by this contract; it needs the owner decision recorded in ADR #221 on PR-HAR-10.

## Extra tools

The image carries a general toolchain. Add a tool your project needs, such as `make`, without rebuilding it: declare it in `extraVolumes` and mount it with `extraVolumeMounts` at a path on the crew's `PATH`, such as `/usr/local/bin`. Specialist shells read and run from the `PATH`, so a mounted tool needs no further configuration once the volume lets it execute. The tool must run on the image's base (Ubuntu, glibc) and architecture; a static binary is the safest choice.

On a cluster that supports [image volumes](https://kubernetes.io/docs/concepts/storage/volumes/#image) and whose container runtime allows execution from them, mount the tool from an OCI image. On Linux, runtimes typically mount image volumes with execution blocked (`noexec`); there the tool fails with permission denied, a static binary included, so use the `emptyDir` pattern below:

```yaml
extraVolumes:
  - name: make
    image: {reference: registry.example/tools/make:4.4}
extraVolumeMounts:
  - {name: make, mountPath: /usr/local/bin/make, subPath: make}
```

On any cluster and runtime, an init container copies it to an `emptyDir`:

```yaml
extraVolumes:
  - {name: tools, emptyDir: {}}
extraInitContainers:
  - name: make
    image: registry.example/tools/make:4.4
    command: [cp, /make, /tools/]
    securityContext:
      allowPrivilegeEscalation: false
      capabilities: {drop: [ALL]}
    volumeMounts: [{name: tools, mountPath: /tools}]
extraVolumeMounts:
  - {name: tools, mountPath: /usr/local/bin/make, subPath: make}
```

The chart renders extra init containers as given; the `securityContext` above is what the `restricted` Pod Security level of the `takt-workspaces` namespace requires of each one. An `extraVolumeMounts` entry must name an `extraVolumes` entry. A Secret or ServiceAccount token in `extraVolumes` fails the render, mounted or not, because the crew's container must not receive Secrets. Extra init containers share the pod's volumes with the crew, so they follow the same rule: a Secret reference in `env` or `envFrom` fails the render, and they mount only `extraVolumes` entries and `workspace`. With `gateway.identity.mode: eks`, the chart adds every extra init container to `eks.amazonaws.com/skip-containers`.

## Networking and sizing

`httpRoute` is disabled by default and renders only Gateway API HTTPRoute (never Ingress). Set `parentRefs`, `hostnames`, `rules`, labels, and annotations as needed by the Gateway controller. The default route rule matches `/` and forwards to the workspace Service. OpenCode v2 serves its browser UI and API from the root path; path-prefix hosting is not guaranteed by this PoC.

`vpa` is disabled by default. If enabled, configure `vpa.updatePolicy` and `vpa.resourcePolicy` for the installed VPA version. `vpa.updatePolicy.updateMode` defaults to `Off` to avoid replacing an active interactive workspace automatically; `Off`, `Initial`, `Recreate` and `Auto` are accepted. `priorityClassName` optionally assigns a cluster PriorityClass to the workspace Pod, and `runtimeClassName` optionally assigns a RuntimeClass; the runtime it selects must meet the Landlock kernel requirement under Prerequisites. CPU/memory requests and limits, pod/container security contexts, probes, ServiceAccount behavior, image, command/args, env, and node placement are configurable.

Defaults target a restricted Pod Security baseline: non-root UID/GID 10001, `RuntimeDefault` seccomp, dropped Linux capabilities (specialist shells run with VFS projection and strict environment scrubbing; process and network isolation is the pod's, so no user namespaces or relaxed `seccomp` are required), `sa-<release>` ServiceAccount names (the chart name is appended when the release name does not contain it), Gateway API v1 HTTPRoute, and External Secrets Operator v1 with a namespaced SecretStore. Override Gateway parent references, store kind/name, labels, annotations, sync metadata, and VPA policy through values. Liveness/readiness/startup probes use TCP by default so HTTP Basic Auth does not make an HTTP probe fail; setting a probe's `path` switches that probe to HTTP GET.

## Ephemeral data and cleanup

The PVC stores the checkout and all runtime writes and is unique to each Helm release. It is mounted through sibling subPaths: `workspace` at the workspace mount, `data`, `state`, and `cache` at the Takt user's XDG directories (OpenCode data, the private VFS store, the memory store under `TAKT_MEMORY_DIR`, tool caches), and `tmp` at `/tmp`. Private state therefore persists with the workspace but never lives inside the workspace tree, which the VFS requires. Uninstall deletes the PVC by default; set `persistence.retain=true` to preserve the PVC object intentionally. Even when a claim is deleted, actual backing PV deletion follows that StorageClass's reclaim policy (`Delete` or `Retain`); verify it before deploying user data. Git changes intended to survive should be pushed to the repository before deleting the workspace. S3/artifact export is outside this chart's scope.

## Verification status

CI lints and renders the chart with a placeholder digest and with defaults, then scans the rendered manifests with Checkov. A successful `helm install` or a running Pod is not evidence of a working Takt workspace.
