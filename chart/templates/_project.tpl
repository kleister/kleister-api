{{/*
What differs per project; the other templates of the chart are the same in
all projects.
*/}}

{{/*
Keys that the process applies while it runs, without a restart. They are left
out of the restart checksum, so a change of only these keys does not roll the
pods. Exactly the keys of HotKeys in pkg/config/classify.go: a test keeps both
lists equal, change them together.
*/}}
{{- define "kleister-api.project.hot" -}}
{{- list
  "log.level"
  "log.pretty"
  "log.color"
  "tracing.sample_ratio"
  "ratelimit.fail"
  "ratelimit.auth.rate"
  "ratelimit.auth.burst"
  "ratelimit.read.rate"
  "ratelimit.read.burst"
  "ratelimit.write.rate"
  "ratelimit.write.burst"
  "ratelimit.upload.rate"
  "ratelimit.upload.burst"
  "ratelimit.scim.rate"
  "ratelimit.scim.burst"
  "i18n.default"
  | toJson -}}
{{- end -}}

{{/* Secret groups of the project, see kleister-api.secrets.catalog. */}}
{{- define "kleister-api.project.secrets" -}}
{{- list | toJson -}}
{{- end -}}

{{/*
Settings the chart computes for a component, as a JSON object of dotted path
and value, applied after the defaults of every chart. Takes root and component.
*/}}
{{- define "kleister-api.project.set" -}}
{{- dict | toJson -}}
{{- end -}}

{{/*
Dotted paths that a component does not get in its configuration file. Takes
root, component and the config.
*/}}
{{- define "kleister-api.project.drop" -}}
{{- list | toJson -}}
{{- end -}}

{{/* Problems of the values that only this project has, a list of messages. */}}
{{- define "kleister-api.project.validate" -}}
{{- list | toJson -}}
{{- end -}}
