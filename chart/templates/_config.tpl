{{/*
The configuration file of a component: values.config with the computed
settings and the file:// references to the mounted secrets. Secret values are
never part of it. Everything that differs per project lives in _project.tpl.
*/}}

{{/* Sets a dotted path of a map, creating the maps on the way. */}}
{{- define "kleister-api.config.setPath" -}}
{{- $node := .dict -}}
{{- $parts := splitList "." .path -}}
{{- range $part := initial $parts -}}
{{- $next := get $node $part -}}
{{- if not $next -}}
{{- $next = dict -}}
{{- $_ := set $node $part $next -}}
{{- end -}}
{{- $node = $next -}}
{{- end -}}
{{- $_ := set $node (last $parts) .value -}}
{{- end -}}

{{/* Removes the keys with a null value, so the file only holds what is set. */}}
{{- define "kleister-api.config.prune" -}}
{{- if kindIs "map" . -}}
{{- $out := dict -}}
{{- range $key, $value := . -}}
{{- if not (kindIs "invalid" $value) -}}
{{- $_ := set $out $key (get (include "kleister-api.config.prune" $value | fromJson) "v") -}}
{{- end -}}
{{- end -}}
{{- dict "v" $out | toJson -}}
{{- else -}}
{{- dict "v" . | toJson -}}
{{- end -}}
{{- end -}}

{{/* Removes the dotted paths of a list from a map. */}}
{{- define "kleister-api.config.drop" -}}
{{- $c := .config -}}
{{- range $path := .paths -}}
{{- $parts := splitList "." $path -}}
{{- $parent := $c -}}
{{- range $part := initial $parts -}}
{{- if kindIs "map" $parent -}}
{{- $parent = default (dict) (get $parent $part) -}}
{{- end -}}
{{- end -}}
{{- if kindIs "map" $parent -}}
{{- $_ := unset $parent (last $parts) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{/*
The secrets of the chart as JSON: a list of groups with the name (the group of
values.secrets, the suffix of the Secret and the directory below
/etc/secrets), whether the profile and the settings need it (enabled), whether
the chart generates a random value when none is given (generate), the
component that mounts it, and the fields: the key of values.secrets.<name>
(field, its Key sibling names the key in the Secret) and the setting of the
configuration that refers to it. A field without a key is not used. Groups of
the project come from kleister-api.project.secrets.
*/}}
{{- define "kleister-api.secrets.catalog" -}}
{{- $c := .Values.config -}}
{{- $s := .Values.secrets -}}
{{- $groups := list -}}
{{- $groups = append $groups (dict "name" "database" "enabled" (ne $c.database.driver "sqlite3") "fields" (list (dict "field" "password" "setting" "database.password"))) -}}
{{- if eq $c.authz.mode "external" -}}
{{- $groups = append $groups (dict "name" "authz" "enabled" true "fields" (list (dict "field" "token" "setting" "authz.token"))) -}}
{{- else -}}
{{- $groups = append $groups (dict "name" "authz" "enabled" (ne $c.authz.driver "sqlite3") "fields" (list (dict "field" "password" "setting" "authz.password"))) -}}
{{- end -}}
{{- $groups = append $groups (dict "name" "queue" "enabled" (ne $c.queue.driver "embedded") "fields" (list (dict "field" "password" "setting" "queue.password") (dict "field" "token" "setting" "queue.token"))) -}}
{{- $groups = append $groups (dict "name" "upload" "enabled" (eq $c.upload.driver "s3") "fields" (list (dict "field" "access" "setting" "upload.access") (dict "field" "secret" "setting" "upload.secret"))) -}}
{{- $groups = append $groups (dict "name" "ratelimit" "enabled" (and $c.ratelimit.enabled (eq $c.ratelimit.driver "redis")) "fields" (list (dict "field" "password" "setting" "ratelimit.password"))) -}}
{{- $groups = append $groups (dict "name" "encrypt" "enabled" true "generate" true "fields" (list (dict "field" "passphrase" "setting" "encrypt.passphrase"))) -}}
{{- $groups = append $groups (dict "name" "session" "enabled" true "generate" true "fields" (list (dict "field" "secret" "setting" "auth.session.secret"))) -}}
{{- $groups = append $groups (dict "name" "dex" "enabled" (eq $c.auth.mode "embedded") "generate" true "fields" (list (dict "field" "secret" "setting" "auth.dex.client.secret"))) -}}
{{- $groups = append $groups (dict "name" "admin" "enabled" $c.admin.create "generate" true "fields" (list (dict "field" "password" "setting" "admin.password"))) -}}
{{- $groups = append $groups (dict "name" "scim" "enabled" $c.scim.enabled "generate" true "fields" (list (dict "field" "token" "setting" "scim.token"))) -}}
{{- $groups = append $groups (dict "name" "metrics" "enabled" (or (not (not $s.metrics.token)) (not (not $s.metrics.existingSecret))) "fields" (list (dict "field" "token" "setting" "metrics.token"))) -}}
{{- $groups = concat $groups (include "kleister-api.project.secrets" . | fromJsonArray) -}}
{{- $out := list -}}
{{- range $group := $groups -}}
{{- $values := get $s $group.name -}}
{{- $fields := list -}}
{{- range $field := $group.fields -}}
{{- $key := get $values (printf "%sKey" $field.field) -}}
{{- if $key -}}
{{- $fields = append $fields (dict "field" $field.field "setting" $field.setting "key" $key "value" (get $values $field.field | default "")) -}}
{{- end -}}
{{- end -}}
{{- $out = append $out (dict "name" $group.name "enabled" $group.enabled "generate" ($group.generate | default false) "component" ($group.component | default "server") "existingSecret" ($values.existingSecret | default "") "fields" $fields) -}}
{{- end -}}
{{- $out | toJson -}}
{{- end -}}

{{/*
The secrets the configuration of a component refers to, as JSON: the setting,
the group and the key of every field of an enabled group that the component
mounts.
*/}}
{{- define "kleister-api.secrets" -}}
{{- $component := .component | default "server" -}}
{{- $list := list -}}
{{- range $group := include "kleister-api.secrets.catalog" .root | fromJsonArray -}}
{{- if and $group.enabled (eq $group.component $component) -}}
{{- range $field := $group.fields -}}
{{- $list = append $list (dict "setting" $field.setting "group" $group.name "key" $field.key) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $list | toJson -}}
{{- end -}}

{{/*
Name of the Secret of a group of secrets: the existing one or the one of the
chart. Takes root and name.
*/}}
{{- define "kleister-api.secretName" -}}
{{- $group := get .root.Values.secrets .name -}}
{{- $group.existingSecret | default (printf "%s-%s" (include "kleister-api.fullname" .root) .name) -}}
{{- end -}}

{{/*
Changes with the secrets the user gives as values and with the names of the
Secrets the user keeps. Generated values are stable once the Secret exists, so
they do not take part.
*/}}
{{- define "kleister-api.secrets.checksum" -}}
{{- $component := .component | default "server" -}}
{{- $parts := list -}}
{{- range $group := include "kleister-api.secrets.catalog" .root | fromJsonArray -}}
{{- if and $group.enabled (eq $group.component $component) -}}
{{- $parts = append $parts (list $group.name $group.existingSecret) -}}
{{- range $field := $group.fields -}}
{{- $parts = append $parts (list $field.key $field.value) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $parts | toJson | sha256sum -}}
{{- end -}}

{{/*
The effective configuration of a component as YAML. Takes a dict with root,
optionally component (server by default) and restartOnly, which also drops the
keys that are applied live.
*/}}
{{- define "kleister-api.config" -}}
{{- $root := .root -}}
{{- $component := .component | default "server" -}}
{{- $c := deepCopy $root.Values.config -}}
{{- include "kleister-api.validate" $root -}}
{{- $_ := set $c.server "addr" (printf "0.0.0.0:%v" $root.Values.server.service.port) -}}
{{- $_ := set $c.server "replicas" (int $root.Values.server.replicas) -}}
{{- $_ := set $c.metrics "addr" (printf "0.0.0.0:%v" $root.Values.server.metrics.internalPort) -}}
{{- $_ := set $c.log "pretty" false -}}
{{- $_ := set $c.log "color" false -}}
{{- if or $root.Values.authFile.providers $root.Values.authFile.connectors -}}
{{- $_ := set $c.auth "config" "/etc/kleister/auth.yaml" -}}
{{- end -}}
{{- range $item := include "kleister-api.secrets" (dict "root" $root "component" $component) | fromJsonArray -}}
{{- include "kleister-api.config.setPath" (dict "dict" $c "path" $item.setting "value" (printf "file:///etc/secrets/%s/%s" $item.group $item.key)) -}}
{{- end -}}
{{- range $path, $value := include "kleister-api.project.set" (dict "root" $root "component" $component) | fromJson -}}
{{- include "kleister-api.config.setPath" (dict "dict" $c "path" $path "value" $value) -}}
{{- end -}}
{{- $drop := list -}}
{{- if eq $c.authz.mode "external" -}}
{{- $drop = concat $drop (list "authz.driver" "authz.address" "authz.port" "authz.name" "authz.username" "authz.options") -}}
{{- else -}}
{{- $drop = concat $drop (list "authz.api" "authz.store") -}}
{{- end -}}
{{- if eq $c.queue.driver "embedded" -}}
{{- $drop = append $drop "queue.address" -}}
{{- $drop = append $drop "queue.username" -}}
{{- else -}}
{{- $drop = append $drop "queue.embedded" -}}
{{- end -}}
{{- $drop = concat $drop (include "kleister-api.project.drop" (dict "root" $root "component" $component "config" $c) | fromJsonArray) -}}
{{- if .restartOnly -}}
{{- $drop = concat $drop (include "kleister-api.project.hot" $root | fromJsonArray) -}}
{{- end -}}
{{- include "kleister-api.config.drop" (dict "config" $c "paths" $drop) -}}
{{- get (include "kleister-api.config.prune" $c | fromJson) "v" | toYaml -}}
{{- end -}}

{{/* The providers file, delivered next to the configuration file. */}}
{{- define "kleister-api.config.providers" -}}
{{- .Values.authFile | toYaml -}}
{{- end -}}

{{/*
Changes with everything of a component that needs a restart: the configuration
without the keys that are applied live, the providers and the secrets the user
gives. Takes root and optionally component.
*/}}
{{- define "kleister-api.restartChecksum" -}}
{{- $component := .component | default "server" -}}
{{- print (include "kleister-api.config" (dict "root" .root "component" $component "restartOnly" true)) (include "kleister-api.config.providers" .root) (include "kleister-api.secrets.checksum" (dict "root" .root "component" $component)) | sha256sum -}}
{{- end -}}

{{/*
The configuration directory and the secrets of a component, mounted without
subPath so that the kubelet updates the files in place. The secrets are files
below /etc/secrets/<group>, the configuration refers to them with file://.
Takes root and optionally component.
*/}}
{{- define "kleister-api.config.volumeMounts" -}}
{{- $component := .component | default "server" -}}
- name: config
  mountPath: /etc/kleister
  readOnly: true
{{- $seen := list }}
{{- range $item := include "kleister-api.secrets" (dict "root" .root "component" $component) | fromJsonArray }}
{{- if not (has $item.group $seen) }}
{{- $seen = append $seen $item.group }}
- name: secret-{{ $item.group }}
  mountPath: /etc/secrets/{{ $item.group }}
  readOnly: true
{{- end }}
{{- end }}
{{- if and (eq $component "server") .root.Values.secrets.providers.existingSecret }}
- name: secret-providers
  mountPath: /etc/secrets/providers
  readOnly: true
{{- end }}
{{- end -}}

{{- define "kleister-api.config.volumes" -}}
{{- $component := .component | default "server" -}}
{{- $root := .root -}}
- name: config
  configMap:
    name: {{ include "kleister-api.fullname" $root }}-{{ $component }}
{{- $seen := list }}
{{- range $item := include "kleister-api.secrets" (dict "root" $root "component" $component) | fromJsonArray }}
{{- if not (has $item.group $seen) }}
{{- $seen = append $seen $item.group }}
- name: secret-{{ $item.group }}
  secret:
    secretName: {{ include "kleister-api.secretName" (dict "root" $root "name" $item.group) }}
{{- end }}
{{- end }}
{{- if and (eq $component "server") $root.Values.secrets.providers.existingSecret }}
- name: secret-providers
  secret:
    secretName: {{ $root.Values.secrets.providers.existingSecret }}
{{- end }}
{{- end -}}

{{/* The arguments of the command of a component: the configuration file. */}}
{{- define "kleister-api.args" -}}
- --config-file
- /etc/kleister/{{ .component | default "server" }}.yaml
{{- end -}}
