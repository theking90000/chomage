{{- define "metrics.controlPlane" -}}
- job_name: apiserver
  scrape_interval: 30s
  scheme: https
  follow_redirects: false
  authorization:
    credentials_file: /var/run/secrets/kubernetes.io/serviceaccount/token
  tls_config:
    ca_file: /var/run/secrets/kubernetes.io/serviceaccount/ca.crt
    server_name: kubernetes.default.svc
  kubernetes_sd_configs:
    - role: node
  relabel_configs:
    - source_labels: [__meta_kubernetes_node_labelpresent_node_role_kubernetes_io_control_plane]
      regex: 'true'
      action: keep
    - source_labels: [__meta_kubernetes_node_address_InternalIP]
      regex: '.+'
      action: keep
    - source_labels: [__meta_kubernetes_node_address_InternalIP]
      target_label: __address__
      regex: '([^:]+)'
      replacement: '${1}:6443'
    - source_labels: [__meta_kubernetes_node_address_InternalIP]
      target_label: __address__
      regex: '(.+:.*)'
      replacement: '[${1}]:6443'
    - source_labels: [__meta_kubernetes_node_name]
      target_label: node
  metric_relabel_configs:
    - source_labels: [__name__]
      action: keep
      regex: 'apiserver_(request_total|request_duration_seconds_(sum|count)|current_inflight_requests)|etcd_(request_duration_seconds_bucket|request_errors_total)'
{{- range $name, $endpoint := .Values.controlPlaneEndpoints }}
{{- range $target := $endpoint.targets }}
{{- if gt (int (last (splitList ":" $target))) 65535 }}
{{- fail "controlPlaneEndpoints ports must be between 1 and 65535" }}
{{- end }}
{{- end }}
- job_name: {{ $name }}
  scrape_interval: 30s
  scheme: https
  follow_redirects: false
  static_configs:
    - targets: {{ $endpoint.targets | toJson }}
  tls_config:
    ca_file: /etc/metrics-tls/{{ $name }}/ca.crt
    cert_file: /etc/metrics-tls/{{ $name }}/tls.crt
    key_file: /etc/metrics-tls/{{ $name }}/tls.key
  metric_relabel_configs:
    - source_labels: [__name__]
      action: keep
      regex: {{ index (dict "scheduler" "scheduler_(pending_pods|schedule_attempts_total|scheduling_attempt_duration_seconds_bucket)" "controllerManager" "workqueue_(depth|retries_total)" "etcd" "etcd_(server_has_leader|mvcc_db_total_size_in_bytes|server_leader_changes_seen_total|disk_wal_fsync_duration_seconds_bucket)") $name | quote }}
{{- end }}
{{- end }}
