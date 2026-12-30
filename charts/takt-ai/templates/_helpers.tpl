{{- define "takt-ai.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- define "takt-ai.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}{{- .Release.Name | trunc 63 | trimSuffix "-" -}}{{- else -}}{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- define "takt-ai.selectorLabels" -}}
app.kubernetes.io/name: {{ include "takt-ai.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "takt-ai.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{ include "takt-ai.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}
{{- define "takt-ai.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}{{- default (printf "sa-%s" (include "takt-ai.fullname" .)) .Values.serviceAccount.name -}}{{- else -}}{{- default "default" .Values.serviceAccount.name -}}{{- end -}}
{{- end -}}
{{/* Released charts carry appVersion == image tag, so the default needs no values. */}}
{{- define "takt-ai.image" -}}
{{- $repository := required "image.repository must be set to a published workspace image" .Values.image.repository -}}
{{- if .Values.image.digest -}}
{{- printf "%s@%s" $repository .Values.image.digest -}}
{{- else -}}
{{- printf "%s:%v" $repository (required "image.tag, image.digest or the chart appVersion must name a published workspace image" (default .Chart.AppVersion .Values.image.tag)) -}}
{{- end -}}
{{- end -}}
{{- define "takt-ai.cloneImage" -}}
{{- $repository := required "workspace.repository.cloneImage must name a published git image" .Values.workspace.repository.cloneImage -}}
{{- if .Values.workspace.repository.cloneImageDigest -}}
{{- printf "%s@%s" $repository .Values.workspace.repository.cloneImageDigest -}}
{{- else -}}
{{- $repository -}}
{{- end -}}
{{- end -}}
{{/*
The crew's container never receives Secret material: every process in it,
specialist shells included, could read it. Secrets go to the gateway sidecar,
which uses them on the crew's behalf. Extra volumes and extra init containers
share the pod's volumes with the crew, so they take no Secrets either.
*/}}
{{- define "takt-ai.crewEnvGuard" -}}
{{- if and (or .Values.gateway.env .Values.gateway.envFrom) (not (or .Values.gateway.config .Values.gateway.providers)) -}}
{{- fail "gateway.env/gateway.envFrom require gateway.config or gateway.providers to render the gateway sidecar" -}}
{{- end -}}
{{- $gatewayEnvNames := list -}}
{{- range .Values.gateway.env -}}
{{- $name := toString .name -}}
{{- if has $name (list "ADMIN_ADDR" "READINESS_ADDR") -}}
{{- fail (printf "gateway.env %s is not allowed: the chart sets it on the gateway sidecar" .name) -}}
{{- end -}}
{{- $gatewayEnvNames = append $gatewayEnvNames $name -}}
{{- end -}}
{{- $crewEnvNames := list -}}
{{- range .Values.server.env -}}{{- $crewEnvNames = append $crewEnvNames (toString .name) -}}{{- end -}}
{{- range .Values.runtime.env -}}{{- $crewEnvNames = append $crewEnvNames (toString .name) -}}{{- end -}}
{{- $credSources := dict -}}
{{- range .Values.gateway.providers -}}
{{- $providerName := toString (default "" .name) -}}
{{- with .credential -}}
{{- $credEnv := toString .env -}}
{{- if has $credEnv (list "ADMIN_ADDR" "READINESS_ADDR") -}}
{{- fail (printf "gateway.providers[%s].credential.env %s is not allowed: the chart sets it on the gateway sidecar" $providerName .env) -}}
{{- end -}}
{{- if has $credEnv $gatewayEnvNames -}}
{{- fail (printf "gateway.providers[%s].credential.env %s collides with a gateway.env name" $providerName $credEnv) -}}
{{- end -}}
{{- $credSource := printf "%s\x00%s" (toString .secretName) (toString .key) -}}
{{- if and (hasKey $credSources $credEnv) (ne (get $credSources $credEnv) $credSource) -}}
{{- fail (printf "gateway.providers[%s].credential.env %s conflicts with another provider's credential source" $providerName $credEnv) -}}
{{- end -}}
{{- $_ := set $credSources $credEnv $credSource -}}
{{- end -}}
{{- range .clientEnv -}}
{{- if has (toString .) $crewEnvNames -}}
{{- fail (printf "gateway.providers[%s].clientEnv %s collides with a server.env or runtime.env name" $providerName .) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- range $source := list "server" "runtime" -}}
{{- range (index $.Values $source).env -}}
{{- if and (kindIs "map" .valueFrom) (hasKey .valueFrom "secretKeyRef") -}}
{{- fail (printf "%s.env %s references a Secret; the crew's container must not receive Secrets: give it to gateway.env and reach it through gateway.config" $source .name) -}}
{{- end -}}
{{- end -}}
{{- range (index $.Values $source).envFrom -}}
{{- if hasKey . "secretRef" -}}
{{- fail (printf "%s.envFrom references a Secret; the crew's container must not receive Secrets: use gateway.envFrom and reach it through gateway.config" $source) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $extraVolumes := dict -}}
{{- range .Values.extraVolumes -}}
{{- $_ := set $extraVolumes (toString .name) . -}}
{{- $sources := list -}}
{{- if hasKey . "projected" -}}{{- $sources = default list .projected.sources -}}{{- end -}}
{{- $secretSource := false -}}
{{- range $sources -}}{{- if or (hasKey . "secret") (hasKey . "serviceAccountToken") -}}{{- $secretSource = true -}}{{- end -}}{{- end -}}
{{- if or (hasKey . "secret") $secretSource -}}
{{- fail (printf "extraVolumes %s is a Secret or token volume; every extra volume can reach the crew's workspace, so it takes no Secrets: give them to the gateway and reach them through gateway.config" .name) -}}
{{- end -}}
{{- end -}}
{{- range .Values.extraVolumeMounts -}}
{{- if not (hasKey $extraVolumes (toString .name)) -}}
{{- fail (printf "extraVolumeMounts %s names no extraVolumes entry; the crew's container mounts only volumes declared there" .name) -}}
{{- end -}}
{{- end -}}
{{- range $init := .Values.extraInitContainers -}}
{{- range $init.env -}}
{{- if and (kindIs "map" .valueFrom) (hasKey .valueFrom "secretKeyRef") -}}
{{- fail (printf "extraInitContainers %s env %s references a Secret; an init container shares volumes with the crew, so it takes no Secrets: give them to the gateway and reach them through gateway.config" $init.name .name) -}}
{{- end -}}
{{- end -}}
{{- range $init.envFrom -}}
{{- if hasKey . "secretRef" -}}
{{- fail (printf "extraInitContainers %s envFrom references a Secret; an init container shares volumes with the crew, so it takes no Secrets: give them to the gateway and reach them through gateway.config" $init.name) -}}
{{- end -}}
{{- end -}}
{{- range $init.volumeMounts -}}
{{- if not (or (hasKey $extraVolumes (toString .name)) (eq (toString .name) "workspace")) -}}
{{- fail (printf "extraInitContainers %s mounts %s; an extra init container mounts only extraVolumes entries and workspace" $init.name .name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{/*
Workload identity is gateway-only and owned by gateway.identity. A
ServiceAccount annotation would hand a cloud identity to every container in
the pod, so it fails the render in every mode.
*/}}
{{- define "takt-ai.identityGuard" -}}
{{- $identity := .Values.gateway.identity -}}
{{- $mode := toString $identity.mode -}}
{{- $tokens := default list $identity.tokens -}}
{{- $hasGateway := or .Values.gateway.config .Values.gateway.providers -}}
{{- if not (has $mode (list "none" "eks" "gke")) -}}
{{- fail (printf "gateway.identity.mode %q is not one of none, eks, gke" $mode) -}}
{{- end -}}
{{- range $key := list "eks.amazonaws.com/role-arn" "iam.gke.io/gcp-service-account" -}}
{{- if and $.Values.serviceAccount.annotations (hasKey $.Values.serviceAccount.annotations $key) -}}
{{- fail (printf "serviceAccount.annotations %s is not allowed: it reaches every container in the pod; set gateway.identity instead" $key) -}}
{{- end -}}
{{- end -}}
{{- if and (ne $mode "none") (not $hasGateway) -}}
{{- fail (printf "gateway.identity.mode %s requires the gateway sidecar: set gateway.config or gateway.providers" $mode) -}}
{{- end -}}
{{- if and (gt (len $tokens) 0) (not $hasGateway) -}}
{{- fail "gateway.identity.tokens requires the gateway sidecar: set gateway.config or gateway.providers" -}}
{{- end -}}
{{- if and (eq $mode "eks") $identity.eks.roleArn (not .Values.serviceAccount.create) -}}
{{- fail "gateway.identity.eks.roleArn requires serviceAccount.create: the chart annotates only a ServiceAccount it owns; with an existing one, use an EKS Pod Identity association and leave roleArn empty" -}}
{{- end -}}
{{- if eq $mode "gke" -}}
{{- if not (regexMatch "^projects/[0-9]+/locations/global/workloadIdentityPools/[^/]+/providers/[^/]+$" (toString $identity.gke.workloadIdentityProvider)) -}}
{{- fail "gateway.identity.gke.workloadIdentityProvider must be projects/NUMBER/locations/global/workloadIdentityPools/POOL/providers/PROVIDER" -}}
{{- end -}}
{{- end -}}
{{- $tokenNames := list -}}
{{- range $i, $token := $tokens -}}
{{- if not (kindIs "map" $token) -}}
{{- fail (printf "gateway.identity.tokens[%d] must be a map" $i) -}}
{{- end -}}
{{- $tokenName := toString (default "" (get $token "name")) -}}
{{- $tokenAudience := toString (default "" (get $token "audience")) -}}
{{- if or (not $tokenName) (not $tokenAudience) -}}
{{- fail (printf "gateway.identity.tokens[%d] requires name and audience" $i) -}}
{{- end -}}
{{- if has $tokenName $tokenNames -}}
{{- fail (printf "gateway.identity.tokens[%s].name must be unique across tokens" $tokenName) -}}
{{- end -}}
{{- $tokenNames = append $tokenNames $tokenName -}}
{{- end -}}
{{- end -}}
{{/* Google external_account credential configuration read by the gateway's ADC. */}}
{{- define "takt-ai.gkeCredentialConfiguration" -}}
{{- $gke := .Values.gateway.identity.gke -}}
{{- $config := dict "type" "external_account" "audience" (printf "//iam.googleapis.com/%s" $gke.workloadIdentityProvider) "subject_token_type" "urn:ietf:params:oauth:token-type:jwt" "token_url" "https://sts.googleapis.com/v1/token" "credential_source" (dict "file" "/var/run/secrets/takt-ai/identity/token" "format" (dict "type" "text")) -}}
{{- with $gke.serviceAccountEmail -}}
{{- $_ := set $config "service_account_impersonation_url" (printf "https://iamcredentials.googleapis.com/v1/projects/-/serviceAccounts/%s:generateAccessToken" .) -}}
{{- end -}}
{{- toPrettyJson $config -}}
{{- end -}}
{{- define "takt-ai.ciliumGuard" -}}
{{- if and .Values.ciliumNetworkPolicy.enabled (not .Values.ciliumNetworkPolicy.spec) -}}
{{- fail "ciliumNetworkPolicy.enabled requires a non-empty ciliumNetworkPolicy.spec" -}}
{{- end -}}
{{- end -}}
{{/*
The gateway's native configuration. Its admin interface is always off: it has
no authentication and the crew's container shares the pod's loopback, so
/config_dump would hand the crew the credentials. The UI, binds and internal
(in-process admin) backends are refused for the same reason, and gateways must
bind loopback. The admin and readiness addresses are set by the sidecar's
ADMIN_ADDR and READINESS_ADDR, which take precedence over this configuration.
gateway.providers entries merge into the same map before the guards run.
*/}}
{{- define "takt-ai.gatewayConfig" -}}
{{- if not (kindIs "map" .Values.gateway.config) -}}
{{- fail "gateway.config must be a map" -}}
{{- end -}}
{{- $config := deepCopy .Values.gateway.config -}}
{{- if hasKey $config "ui" -}}
{{- fail "gateway.config.ui is not supported: the UI is unauthenticated and the crew shares the pod's network" -}}
{{- end -}}
{{- if hasKey $config "binds" -}}
{{- fail "gateway.config.binds is not supported: define listeners under gateway.config.gateways with bindAddress 127.0.0.1" -}}
{{- end -}}
{{- $backends := list -}}
{{- range (default list (get $config "backends")) -}}{{- $backends = append $backends . -}}{{- end -}}
{{- range (default list (get $config "routes")) -}}{{- $backends = concat $backends (default list .backends) -}}{{- end -}}
{{- range (default list (get $config "routeGroups")) -}}{{- range (default list .routes) -}}{{- $backends = concat $backends (default list .backends) -}}{{- end -}}{{- end -}}
{{- range $backends -}}
{{- if and (kindIs "map" .) (hasKey . "internal") -}}
{{- fail "gateway.config backends with internal are not supported: they reach the unauthenticated admin interface" -}}
{{- end -}}
{{- end -}}
{{- $settings := dict -}}
{{- if hasKey $config "config" -}}
{{- $raw := get $config "config" -}}
{{- if ne $raw nil -}}
{{- if not (kindIs "map" $raw) -}}
{{- fail "gateway.config.config must be a map" -}}
{{- end -}}
{{- $settings = $raw -}}
{{- end -}}
{{- end -}}
{{- if and (hasKey $settings "adminAddr") (ne (toString (get $settings "adminAddr")) "off") -}}
{{- fail "gateway.config.config.adminAddr must be \"off\": the admin interface is unauthenticated and the crew shares the pod's loopback" -}}
{{- end -}}
{{- if hasKey $settings "readinessAddr" -}}
{{- fail "gateway.config.config.readinessAddr is not supported: the chart sets the readiness address its probes check" -}}
{{- end -}}
{{- $gateways := dict -}}
{{- if hasKey $config "gateways" -}}
{{- $gateways = get $config "gateways" -}}
{{- if not (kindIs "map" $gateways) -}}
{{- fail "gateway.config.gateways must be a map" -}}
{{- end -}}
{{- range $gwName, $gw := $gateways -}}
{{- if not (kindIs "map" $gw) -}}
{{- fail (printf "gateway.config.gateways.%s must be a map" $gwName) -}}
{{- end -}}
{{- $bind := toString (default "" (get $gw "bindAddress")) -}}
{{- if not (or (eq $bind "127.0.0.1") (eq $bind "::1")) -}}
{{- fail (printf "gateway.config.gateways.%s.bindAddress must be 127.0.0.1 or ::1" $gwName) -}}
{{- end -}}
{{- $port := toString (default "" (get $gw "port")) -}}
{{- $readinessPort := include "takt-ai.gatewayReadinessPort" $ -}}
{{- if eq $port (toString $.Values.port) -}}
{{- fail (printf "gateway.config.gateways.%s.port must not collide with port %v" $gwName $.Values.port) -}}
{{- end -}}
{{- if eq $port (toString $.Values.service.port) -}}
{{- fail (printf "gateway.config.gateways.%s.port must not collide with service port %v" $gwName $.Values.service.port) -}}
{{- end -}}
{{- if eq $port $readinessPort -}}
{{- fail (printf "gateway.config.gateways.%s.port must not collide with gateway readiness port %s" $gwName $readinessPort) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $routes := list -}}
{{- if hasKey $config "routes" -}}
{{- $routes = get $config "routes" -}}
{{- end -}}
{{- $providers := default list .Values.gateway.providers -}}
{{- if $providers -}}
{{- $providerNames := list -}}
{{- $providerPorts := list -}}
{{- range $i, $provider := $providers -}}
{{- if not (kindIs "map" $provider) -}}
{{- fail (printf "gateway.providers[%d] must be a map" $i) -}}
{{- end -}}
{{- $providerName := toString (default "" (get $provider "name")) -}}
{{- $providerPort := get $provider "port" -}}
{{- $upstream := toString (default "" (get $provider "upstream")) -}}
{{- if or (not $providerName) (not $providerPort) (not $upstream) -}}
{{- fail (printf "gateway.providers[%d] requires name, port and upstream" $i) -}}
{{- end -}}
{{- $hasCredential := hasKey $provider "credential" -}}
{{- $hasAuth := hasKey $provider "auth" -}}
{{- if and $hasCredential $hasAuth -}}
{{- fail (printf "gateway.providers[%s] sets both credential and auth; a provider uses one backend auth mechanism: credential or auth" $providerName) -}}
{{- end -}}
{{- if has $providerName $providerNames -}}
{{- fail (printf "gateway.providers[%s].name must be unique across providers" $providerName) -}}
{{- end -}}
{{- if hasKey $gateways $providerName -}}
{{- fail (printf "gateway.providers[%s].name collides with a gateway.config.gateways key" $providerName) -}}
{{- end -}}
{{- range $routes -}}
{{- if and (kindIs "map" .) (eq (toString (default "" (get . "name"))) $providerName) -}}
{{- fail (printf "gateway.providers[%s].name collides with a gateway.config.routes name" $providerName) -}}
{{- end -}}
{{- end -}}
{{- $portText := toString $providerPort -}}
{{- if eq $portText (toString $.Values.port) -}}
{{- fail (printf "gateway.providers[%s].port %v must not collide with port %v" $providerName $providerPort $.Values.port) -}}
{{- end -}}
{{- if eq $portText (toString $.Values.service.port) -}}
{{- fail (printf "gateway.providers[%s].port %v must not collide with service port %v" $providerName $providerPort $.Values.service.port) -}}
{{- end -}}
{{- $readinessPort := include "takt-ai.gatewayReadinessPort" $ -}}
{{- if eq $portText $readinessPort -}}
{{- fail (printf "gateway.providers[%s].port %v must not collide with gateway readiness port %s" $providerName $providerPort $readinessPort) -}}
{{- end -}}
{{- if has $portText $providerPorts -}}
{{- fail (printf "gateway.providers[%s].port %v must not collide with another provider's port" $providerName $providerPort) -}}
{{- end -}}
{{- range $gwName, $gw := $gateways -}}
{{- if eq (toString (default "" (get $gw "port"))) $portText -}}
{{- fail (printf "gateway.providers[%s].port %v must not collide with gateway.config.gateways.%s.port" $providerName $providerPort $gwName) -}}
{{- end -}}
{{- end -}}
{{- $providerNames = append $providerNames $providerName -}}
{{- $providerPorts = append $providerPorts $portText -}}
{{- $policies := dict -}}
{{- if get $provider "tls" -}}
{{- $_ := set $policies "backendTLS" dict -}}
{{- end -}}
{{- if $hasCredential -}}
{{- $credential := get $provider "credential" -}}
{{- $envName := toString (default "" (get $credential "env")) -}}
{{- $header := "Authorization" -}}
{{- if hasKey $credential "header" -}}{{- $header = toString (get $credential "header") -}}{{- end -}}
{{- $prefix := "Bearer " -}}
{{- if hasKey $credential "prefix" -}}{{- $prefix = toString (get $credential "prefix") -}}{{- end -}}
{{- $keyAuth := dict "value" (printf "$%s" $envName) -}}
{{- if or (ne $header "Authorization") (ne $prefix "Bearer ") -}}
{{- $_ := set $keyAuth "location" (dict "header" (dict "name" $header "prefix" $prefix)) -}}
{{- end -}}
{{- $_ := set $policies "backendAuth" (dict "key" $keyAuth) -}}
{{- else if $hasAuth -}}
{{- $_ := set $policies "backendAuth" (get $provider "auth") -}}
{{- end -}}
{{- $_ := set $gateways $providerName (dict "bindAddress" "127.0.0.1" "port" $providerPort) -}}
{{- $routes = append $routes (dict "name" $providerName "gateways" (list $providerName) "backends" (list (dict "host" $upstream "policies" $policies))) -}}
{{- end -}}
{{- $_ := set $config "gateways" $gateways -}}
{{- $_ := set $config "routes" $routes -}}
{{- end -}}
{{- $_ := set $config "config" $settings -}}
{{- toYaml $config -}}
{{- end -}}
{{- define "takt-ai.gatewayReadinessPort" -}}15021{{- end -}}
{{- define "takt-ai.gatewayImage" -}}
{{- if .Values.gateway.image.digest -}}
{{- printf "%s@%s" .Values.gateway.image.repository .Values.gateway.image.digest -}}
{{- else -}}
{{- printf "%s:%s" .Values.gateway.image.repository (required "gateway.image.tag or gateway.image.digest must name an agentgateway image" .Values.gateway.image.tag) -}}
{{- end -}}
{{- end -}}
