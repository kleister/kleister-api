{{- define "kleister-api.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "kleister-api.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "kleister-api.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "kleister-api.labels" -}}
helm.sh/chart: "{{ include "kleister-api.chart" . }}"
app.kubernetes.io/name: "kleister-api"
app.kubernetes.io/instance: "{{ .Release.Name }}"
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
{{- with .Values.labels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "kleister-api.server.labels" -}}
{{- include "kleister-api.labels" . }}
app.kubernetes.io/component: server
{{- end -}}

{{- define "kleister-api.migrate.labels" -}}
{{- include "kleister-api.labels" . }}
app.kubernetes.io/component: migrate
{{- end -}}

{{- define "kleister-api.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
    {{ default "kleister-api" .Values.serviceAccount.name }}
{{- else -}}
    {{ default "default" .Values.serviceAccount.name }}
{{- end -}}
{{- end -}}

{{- define "kleister-api.server.selectorLabels" -}}
app.kubernetes.io/name: kleister-api
app.kubernetes.io/component: server
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "kleister-api.claimName" -}}
{{- .Values.persistence.existingClaim | default (printf "%s-data" (include "kleister-api.fullname" .)) -}}
{{- end -}}

{{- define "kleister-api.persistent" -}}
{{- if and (eq .Values.profile "standalone") .Values.persistence.enabled -}}true{{- end -}}
{{- end -}}

{{/*
Refuses combinations the server would refuse or that cannot work. One message
per problem, like the server does with server.strict.
*/}}
{{- define "kleister-api.validate" -}}
{{- $problems := list -}}
{{- $c := .Values.config -}}
{{- if not (has .Values.profile (list "standalone" "ha")) -}}
{{- $problems = append $problems (printf "profile must be standalone or ha, got %q" .Values.profile) -}}
{{- end -}}
{{- if and (eq .Values.profile "standalone") (gt (int .Values.server.replicas) 1) -}}
{{- $problems = append $problems "profile standalone runs exactly one replica, use profile ha for more" -}}
{{- end -}}
{{- if or (eq .Values.profile "ha") (gt (int .Values.server.replicas) 1) -}}
{{- if eq $c.database.driver "sqlite3" -}}
{{- $problems = append $problems "config.database.driver sqlite3 cannot be shared by several replicas" -}}
{{- end -}}
{{- if and (eq $c.authz.mode "embedded") (eq $c.authz.driver "sqlite3") -}}
{{- $problems = append $problems "config.authz embedded on sqlite3 cannot be shared by several replicas, use a networked driver or config.authz.mode external" -}}
{{- end -}}
{{- if eq $c.queue.driver "embedded" -}}
{{- $problems = append $problems "config.queue.driver embedded cannot be shared by several replicas, use nats" -}}
{{- end -}}
{{- if and (eq $c.upload.driver "file") (not .Values.persistence.existingClaim) -}}
{{- $problems = append $problems "config.upload.driver file needs an object store (s3) or persistence.existingClaim on a shared volume" -}}
{{- end -}}
{{- if and (eq $c.ratelimit.enabled true) (eq $c.ratelimit.driver "memory") -}}
{{- $problems = append $problems "config.ratelimit.driver memory is per replica, use redis" -}}
{{- end -}}
{{- end -}}
{{- if and (or (eq .Values.profile "ha") (gt (int .Values.server.replicas) 1)) (include "kleister-api.migrate.builtin" .) -}}
{{- $problems = append $problems "several replicas need the migrate hook job, set migrate.enabled to true: the built-in migrations of the server must be off with more than one replica" -}}
{{- end -}}
{{- if and (eq $c.authz.mode "external") (not $c.authz.api) -}}
{{- $problems = append $problems "config.authz.api is required for config.authz.mode external" -}}
{{- end -}}
{{- if and (eq $c.queue.driver "nats") (not $c.queue.address) -}}
{{- $problems = append $problems "config.queue.address is required for an external queue" -}}
{{- end -}}
{{- if and $c.ratelimit.enabled (eq $c.ratelimit.driver "redis") (not $c.ratelimit.address) -}}
{{- $problems = append $problems "config.ratelimit.address is required for the redis rate limiter" -}}
{{- end -}}
{{- $file := .Values.authFile -}}
{{- $providers := concat (default (list) $c.auth.providers) (default (list) $file.providers) -}}
{{- $connectors := concat (default (list) $c.auth.dex.connectors) (default (list) $file.connectors) -}}
{{- if and (eq $c.auth.mode "external") (not $providers) -}}
{{- $problems = append $problems "config.auth.mode external needs at least one provider in config.auth.providers or authFile.providers" -}}
{{- end -}}
{{- $names := list -}}
{{- range $p := $providers -}}
{{- if has $p.name $names -}}
{{- $problems = append $problems (printf "provider name %q is used twice in config.auth.providers and authFile.providers" $p.name) -}}
{{- end -}}
{{- $names = append $names $p.name -}}
{{- end -}}
{{- $ids := list -}}
{{- range $cn := $connectors -}}
{{- if has $cn.id $ids -}}
{{- $problems = append $problems (printf "connector id %q is used twice in config.auth.dex.connectors and authFile.connectors" $cn.id) -}}
{{- end -}}
{{- $ids = append $ids $cn.id -}}
{{- end -}}
{{- if and (eq $c.upload.driver "s3") (or (not $c.upload.endpoint) (not $c.upload.bucket)) -}}
{{- $problems = append $problems "config.upload.endpoint and config.upload.bucket are required for s3" -}}
{{- end -}}
{{- $problems = concat $problems (include "kleister-api.project.validate" . | fromJsonArray) -}}
{{- if $problems -}}
{{- fail (printf "invalid values:\n - %s" (join "\n - " $problems)) -}}
{{- end -}}
{{- end -}}

{{/*
Environment of the migrate hook job, the only place with environment
variables: a pre-install hook runs before the ConfigMap and the Secrets of the
release exist, so the job carries the little it needs itself, the database and
the authorization datastore, and never mounts anything of the release.
Passwords come from the Secret of the hook (see migrate-secret.yaml) or from
an existing Secret that the user keeps.
*/}}
{{/*
The migrate hook job runs with a networked database only. With it the server
does not migrate on start, without it (SQLite, one volume) it does.
*/}}
{{- define "kleister-api.migrate.enabled" -}}
{{- if and .Values.migrate.enabled (ne .Values.config.database.driver "sqlite3") -}}true{{- end -}}
{{- end -}}

{{/*
Whether the server migrates by itself at start (database.migrate). The hook
job owns the schema whenever it runs, except for an embedded authorization
datastore on SQLite: that file lives in the pod, the job cannot prepare it.
*/}}
{{- define "kleister-api.migrate.builtin" -}}
{{- if or (not (include "kleister-api.migrate.enabled" .)) (and (eq .Values.config.authz.mode "embedded") (eq .Values.config.authz.driver "sqlite3")) -}}true{{- end -}}
{{- end -}}

{{- define "kleister-api.migrate.secretName" -}}
{{- printf "%s-migrate" (include "kleister-api.fullname" .) -}}
{{- end -}}

{{- define "kleister-api.migrate.environment" -}}
{{- $c := .Values.config -}}
{{- $s := .Values.secrets -}}
{{- $root := . -}}
{{- $env := list -}}
{{- $env = append $env (dict "name" "KLEISTER_API_DATABASE_DRIVER" "value" $c.database.driver) -}}
{{- if ne $c.database.driver "sqlite3" -}}
{{- range $key, $val := dict "ADDRESS" $c.database.address "PORT" $c.database.port "USERNAME" $c.database.username -}}
{{- if $val -}}{{- $env = append $env (dict "name" (printf "KLEISTER_API_DATABASE_%s" $key) "value" (toString $val)) -}}{{- end -}}
{{- end -}}
{{- end -}}
{{- $env = append $env (dict "name" "KLEISTER_API_DATABASE_NAME" "value" $c.database.name) -}}
{{- if $c.database.options -}}
{{- $opts := list -}}
{{- range $key, $val := $c.database.options -}}{{- $opts = append $opts (printf "%s=%s" $key $val) -}}{{- end -}}
{{- $env = append $env (dict "name" "KLEISTER_API_DATABASE_OPTIONS" "value" (join "," $opts)) -}}
{{- end -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_MODE" "value" $c.authz.mode) -}}
{{- if eq $c.authz.mode "external" -}}
{{- range $key, $val := dict "API" $c.authz.api "STORE" $c.authz.store -}}
{{- if $val -}}{{- $env = append $env (dict "name" (printf "KLEISTER_API_AUTHZ_%s" $key) "value" (toString $val)) -}}{{- end -}}
{{- end -}}
{{- else -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_DRIVER" "value" $c.authz.driver) -}}
{{- range $key, $val := dict "ADDRESS" $c.authz.address "PORT" $c.authz.port "USERNAME" $c.authz.username -}}
{{- if $val -}}{{- $env = append $env (dict "name" (printf "KLEISTER_API_AUTHZ_%s" $key) "value" (toString $val)) -}}{{- end -}}
{{- end -}}
{{- if eq $c.authz.driver "sqlite3" -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_NAME" "value" "/tmp/authz.sqlite3") -}}
{{- else -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_NAME" "value" $c.authz.name) -}}
{{- end -}}
{{- end -}}
{{- $hook := include "kleister-api.migrate.secretName" . -}}
{{- if ne $c.database.driver "sqlite3" -}}
{{- $env = append $env (dict "name" "KLEISTER_API_DATABASE_PASSWORD" "secret" (default $hook $s.database.existingSecret) "key" (ternary $s.database.passwordKey "database-password" (not (not $s.database.existingSecret)))) -}}
{{- end -}}
{{- if eq $c.authz.mode "external" -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_TOKEN" "secret" (default $hook $s.authz.existingSecret) "key" (ternary $s.authz.tokenKey "authz-token" (not (not $s.authz.existingSecret)))) -}}
{{- else if ne $c.authz.driver "sqlite3" -}}
{{- $env = append $env (dict "name" "KLEISTER_API_AUTHZ_PASSWORD" "secret" (default $hook $s.authz.existingSecret) "key" (ternary $s.authz.passwordKey "authz-password" (not (not $s.authz.existingSecret)))) -}}
{{- end -}}
{{- range $item := $env }}
- name: {{ $item.name }}
  {{- if hasKey $item "secret" }}
  valueFrom:
    secretKeyRef:
      name: {{ $item.secret | quote }}
      key: {{ $item.key | quote }}
  {{- else }}
  value: {{ $item.value | quote }}
  {{- end }}
{{- end }}
{{- end -}}
