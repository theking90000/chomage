{{- define "grafana.sidecars" -}}
{{- range $index, $type := list "dashboard" "datasource" }}
- name: {{ $type }}s
  image: kiwigrid/k8s-sidecar:2.20.1@sha256:3260acaa04490c2dcab11f08040cf4267ee7212a4320d8e86f608ee51078ca42
  restartPolicy: Always
  resources:
    requests: {cpu: 10m, memory: 128Mi}
    limits: {memory: 128Mi}
  securityContext:
    allowPrivilegeEscalation: false
    capabilities: {drop: ["ALL"]}
  # Wait for the first list before Grafana can prune absent resources.
  startupProbe:
    httpGet: {path: /healthz, port: {{ add 8080 $index }}}
    periodSeconds: 2
    failureThreshold: 60
  {{- if eq $type "datasource" }}
  # Grafana 13.4.1 can lose the prune flag on initial provisioning.
  # Defer one reload until Grafana is up. Blocking the first LIST here
  # would deadlock startup because Grafana waits for both sidecars.
  command: [/bin/sh, -ec]
  args:
    - |
      (
        until wget -Y off -q -T 3 -O /dev/null http://127.0.0.1:3000/api/health 2>/dev/null; do sleep 2; done
        if ls /files/*.yaml /files/*.yml 2>/dev/null | grep -q .; then
          python -c 'import os, helpers; helpers.request(os.environ["REQ_URL"], "POST")'
        fi
      ) &
      exec python -u -m sidecar
  {{- end }}
  env:
    - {name: HEALTH_PORT, value: {{ add 8080 $index | quote }}}
    - {name: RESOURCE, value: configmap}
    - {name: METHOD, value: WATCH}
    - {name: NAMESPACE, value: {{ join "," $.Values.discoveryNamespaces | quote }}}
    - {name: LABEL, value: grafana.chomage.dev/{{ $type }}}
    - {name: LABEL_VALUE, value: "true"}
    - {name: FOLDER, value: /files}
    - {name: FOLDER_ANNOTATION_RESTRICT, value: "true"}
    - {name: UNIQUE_FILENAMES, value: "true"}
    {{- if eq $type "dashboard" }}
    - {name: FOLDER_ANNOTATION, value: grafana.chomage.dev/folder}
    {{- else }}
    - {name: FOLDER_ANNOTATION, value: ""}
    - {name: REQ_URL, value: "http://127.0.0.1:3000/api/admin/provisioning/datasources/reload"}
    - {name: REQ_METHOD, value: POST}
    - {name: REQ_SKIP_INIT, value: "true"}
    - {name: REQ_TOKEN_HEADER, value: X-Grafana-Reload}
    - {name: REQ_TOKEN_FILE, value: /var/run/grafana/token}
    {{- end }}
  volumeMounts:
    - {name: {{ $type }}s, mountPath: /files}
    - {name: api-access, mountPath: /var/run/secrets/kubernetes.io/serviceaccount, readOnly: true}
    {{- if eq $type "datasource" }}
    - {name: reload, mountPath: /var/run/grafana, readOnly: true}
    {{- end }}
{{- end }}
{{- end }}
