{{- define "dashboard.selector" -}}
app.kubernetes.io/name: chomage-dashboard
app.kubernetes.io/instance: {{ .Release.Name | quote }}
{{- end -}}

{{- define "dashboard.labels" -}}
{{ include "dashboard.selector" . }}
app.kubernetes.io/part-of: chomage
app.kubernetes.io/managed-by: {{ .Release.Service | quote }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | quote }}
{{- end -}}

{{- define "dashboard.validate" -}}
{{- if eq .Values.git.readerSecret .Values.git.writerSecret -}}
  {{- fail "git.writerSecret must differ from git.readerSecret" -}}
{{- end -}}
{{- $resources := .Values.resources -}}
{{- range $name, $suffix := dict "cpu" "m" "memory" "Mi" "ephemeral-storage" "Mi" -}}
  {{- $request := index $resources.requests $name | trimSuffix $suffix | int64 -}}
  {{- $limit := index $resources.limits $name | trimSuffix $suffix | int64 -}}
  {{- if gt $request $limit -}}
    {{- fail (printf "resources.requests.%s exceeds its limit" $name) -}}
  {{- end -}}
{{- end -}}
{{- if gt (.Values.scratchSize | trimSuffix "Mi" | int64) (index $resources.limits "ephemeral-storage" | trimSuffix "Mi" | int64) -}}
  {{- fail "scratchSize exceeds the ephemeral-storage limit" -}}
{{- end -}}
{{- end -}}
