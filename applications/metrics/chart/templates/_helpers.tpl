{{- define "metrics.claimName" -}}
{{- default (printf "%s-data" .Release.Name) .Values.claimName -}}
{{- end -}}
{{- define "metrics.scraperNodes" -}}
{{- default (dict "node-role.kubernetes.io/control-plane" "") .Values.scraperNodeSelector | toJson -}}
{{- end -}}
