{{- /*
Copyright The releve Authors
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{- /* Labels every object of the chart carries. Takes $. */ -}}
{{- define "releve.labels" -}}
app.kubernetes.io/name: releve
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- /*
Selector labels of one profile's pods of one component, session or
proxy. Takes (dict "root" $ "profile" <name> "component" <component>).
*/ -}}
{{- define "releve.selector" -}}
app.kubernetes.io/name: releve
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
releve.aimd54.github.io/profile: {{ .profile }}
{{- end -}}

{{- /* The name of a profile's proxy objects. Takes the profile name. */ -}}
{{- define "releve.proxyName" -}}
releve-proxy-{{ . }}
{{- end -}}

{{- /*
The hosts a profile's proxy allows, as a JSON list: the agent's own
(Anthropic's API and login for Claude Code), then the profile's, sorted
and without repeats. Takes the profile.
*/ -}}
{{- define "releve.allowlist" -}}
{{- $hosts := list -}}
{{- if eq .agent "claude-code" -}}
{{- $hosts = list "api.anthropic.com" "platform.claude.com" -}}
{{- end -}}
{{- concat $hosts (.egress | default list) | uniq | sortAlpha | toJson -}}
{{- end -}}

{{- /* The egress rule to cluster DNS, as one list item. Takes $. */ -}}
{{- define "releve.dnsEgress" -}}
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: {{ .Values.dns.namespace }}
      podSelector:
        matchLabels:
          {{- toYaml .Values.dns.podLabels | nindent 10 }}
  ports:
    - protocol: UDP
      port: 53
    - protocol: TCP
      port: 53
{{- end -}}

{{- /*
A profile's session image: its own, or its agent's from images.session.
Takes (dict "root" $ "name" <name> "profile" <profile>).
*/ -}}
{{- define "releve.sessionImage" -}}
{{- $default := .root.Values.images.session.opencode -}}
{{- if eq .profile.agent "claude-code" -}}
{{- $default = .root.Values.images.session.claudeCode -}}
{{- end -}}
{{- $image := .profile.image | default $default -}}
{{- if not $image -}}
{{- fail (printf "profile %s: no session image: set its image, or images.session for agent %s" .name .profile.agent) -}}
{{- end -}}
{{- $image -}}
{{- end -}}

{{/* A numeric id as plain digits, whether it arrived as a string, an integer or a float. */}}
{{- define "releve.id" -}}
{{- if kindIs "string" . }}{{ . }}{{ else }}{{ int64 . }}{{ end -}}
{{- end }}
