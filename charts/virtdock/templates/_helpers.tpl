{{/*
Chart name, overridable with nameOverride.
*/}}
{{- define "virtdock.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Fully qualified app name, truncated to 63 characters because some Kubernetes
name fields are limited to that. If the release name already contains the
chart name it is used as is.
*/}}
{{- define "virtdock.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Chart name and version, as used by the chart label.
*/}}
{{- define "virtdock.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels.
*/}}
{{- define "virtdock.labels" -}}
helm.sh/chart: {{ include "virtdock.chart" . }}
{{ include "virtdock.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels.
*/}}
{{- define "virtdock.selectorLabels" -}}
app.kubernetes.io/name: {{ include "virtdock.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Container image reference: repository@digest when a digest is set, otherwise
repository:tag with the tag defaulting to the chart's appVersion.
*/}}
{{- define "virtdock.image" -}}
{{- if .Values.image.digest }}
{{- printf "%s@%s" .Values.image.repository .Values.image.digest }}
{{- else }}
{{- printf "%s:%s" .Values.image.repository (.Values.image.tag | default .Chart.AppVersion | toString) }}
{{- end }}
{{- end }}

{{/*
Name of the Secret holding the rendered config file.
*/}}
{{- define "virtdock.configSecretName" -}}
{{- printf "%s-config" (include "virtdock.fullname" .) }}
{{- end }}

{{/*
Name of the Secret holding the SSH key and known_hosts: ssh.existingSecret, or
the one the chart creates from ssh.privateKey.
*/}}
{{- define "virtdock.sshSecretName" -}}
{{- default (printf "%s-ssh" (include "virtdock.fullname" .)) .Values.ssh.existingSecret }}
{{- end }}

{{/*
"true" when an SSH key is mounted, and empty otherwise.
*/}}
{{- define "virtdock.hasSSH" -}}
{{- if or .Values.ssh.existingSecret .Values.ssh.privateKey -}}
true
{{- end -}}
{{- end }}

{{/*
The external URL: config.baseURL when set, else https://<first HTTPRoute
hostname> when the route is enabled, else empty (virtdock then derives it from
each request's Host and X-Forwarded-Proto).
*/}}
{{- define "virtdock.baseURL" -}}
{{- if .Values.config.baseURL -}}
{{- .Values.config.baseURL | trimSuffix "/" -}}
{{- else if and .Values.httpRoute.enabled .Values.httpRoute.hostnames -}}
{{- printf "https://%s" (first .Values.httpRoute.hostnames) -}}
{{- end -}}
{{- end }}

{{/*
The config file: config from values, with the address, data directory, SSH
paths and baseURL the pod layout needs filled in.
*/}}
{{- define "virtdock.config" -}}
{{- $cfg := deepCopy .Values.config -}}
{{- $_ := set $cfg "listen" ":8080" -}}
{{- $_ = set $cfg "dataDir" "/data" -}}
{{- with include "virtdock.baseURL" . -}}
{{- $_ = set $cfg "baseURL" . -}}
{{- end -}}
{{- $ssh := $cfg.ssh | default dict -}}
{{- if include "virtdock.hasSSH" . -}}
{{- if not $ssh.identityFiles -}}
{{- $_ = set $ssh "identityFiles" (list "/etc/virtdock/ssh/id_ed25519") -}}
{{- end -}}
{{- if not $ssh.knownHostsFiles -}}
{{- $_ = set $ssh "knownHostsFiles" (list "/etc/virtdock/ssh/known_hosts") -}}
{{- end -}}
{{- end -}}
{{- $_ = set $cfg "ssh" $ssh -}}
{{- toYaml $cfg -}}
{{- end }}

{{/*
"true" when more than one pod may run: several replicas or an autoscaler.
*/}}
{{- define "virtdock.multi" -}}
{{- if or .Values.autoscaling.enabled (gt (int .Values.replicaCount) 1) -}}
true
{{- end -}}
{{- end }}

{{/*
"true" when /data is a PersistentVolumeClaim: persistence is on and only one
pod runs (several pods share everything through postgres instead).
*/}}
{{- define "virtdock.persistent" -}}
{{- if and .Values.persistence.enabled (not (include "virtdock.multi" .)) -}}
true
{{- end -}}
{{- end }}

{{/*
Checks of settings that can't work together.
*/}}
{{- define "virtdock.validate" -}}
{{- $driver := .Values.database.driver | default "sqlite" -}}
{{- if and (eq $driver "postgres") (not (or .Values.database.url .Values.database.existingSecret)) -}}
{{- fail "database.driver is postgres: set database.url or database.existingSecret" -}}
{{- end -}}
{{- if and (include "virtdock.multi" .) (ne $driver "postgres") -}}
{{- fail "more than one replica (replicaCount > 1 or autoscaling) needs database.driver postgres: sqlite is a file in one pod" -}}
{{- end -}}
{{- if and (eq (.Values.cluster.driver | default "") "valkey") (not (or .Values.cluster.url .Values.cluster.existingSecret)) -}}
{{- fail "cluster.driver is valkey: set cluster.url or cluster.existingSecret" -}}
{{- end -}}
{{- if and (include "virtdock.multi" .) .Values.persistence.existingClaim -}}
{{- fail "persistence.existingClaim is for one replica; with several, /data is an emptyDir" -}}
{{- end -}}
{{- end }}
