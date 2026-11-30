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
{{- with .Values.commonLabels }}{{ toYaml . }}{{- end }}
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
{{/*
The crew's container never receives Secret material: every process in it,
specialist shells included, could read it. Secrets go to the gateway sidecar,
which uses them on the crew's behalf.
*/}}
{{- define "takt-ai.crewEnvGuard" -}}
{{- if and (or .Values.gateway.env .Values.gateway.envFrom) (not .Values.gateway.config) -}}
{{- fail "gateway.env/gateway.envFrom require gateway.config to render the gateway sidecar" -}}
{{- end -}}
{{- range .Values.gateway.env -}}
{{- if has (toString .name) (list "ADMIN_ADDR" "READINESS_ADDR") -}}
{{- fail (printf "gateway.env %s is not allowed: the chart sets it on the gateway sidecar" .name) -}}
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
{{- end -}}
{{/*
The gateway's native configuration. Its admin interface is always off: it has
no authentication and the crew's container shares the pod's loopback, so
/config_dump would hand the crew the credentials. The UI, binds and internal
(in-process admin) backends are refused for the same reason, and gateways must
bind loopback. The admin and readiness addresses are set by the sidecar's
ADMIN_ADDR and READINESS_ADDR, which take precedence over this configuration.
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
{{- if hasKey $config "gateways" -}}
{{- $gateways := get $config "gateways" -}}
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
{{- if eq $port $readinessPort -}}
{{- fail (printf "gateway.config.gateways.%s.port must not collide with gateway readiness port %s" $gwName $readinessPort) -}}
{{- end -}}
{{- end -}}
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
