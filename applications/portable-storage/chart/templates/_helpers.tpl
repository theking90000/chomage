{{- define "portable.receiverNames" -}}
{{- $names := list -}}
{{- if ne (len .Values.receivers) (len (uniq .Values.receivers)) }}{{ fail "duplicate receiver" }}{{ end -}}
{{- range $node := .Values.receivers -}}
{{- if or (gt (len $node) 253) (not (regexMatch "^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$" $node)) }}{{ fail "invalid receiver name" }}{{ end -}}
{{- $names = append $names (printf "node-%.20s" (sha256sum $node)) -}}
{{- end -}}
{{- if not $names }}{{ fail "set receivers to the Kubernetes node names allowed to receive storage" }}{{ end -}}
{{- $names | toJson -}}
{{- end -}}
{{- define "portable.receiverSubjects" -}}
{{- range $node := .Values.receivers }}
- {kind: ServiceAccount, namespace: chomage-portable, name: node-{{ sha256sum $node | trunc 20 }}}
{{- end -}}
{{- end -}}
