{{- define "metrics.claimName" -}}
{{- default (printf "%s-data" .Release.Name) .Values.claimName -}}
{{- end -}}
