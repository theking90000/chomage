{{/* Match resource declarations to the scheduled pod by UID. Translate
the exporter's labels to the names used by cAdvisor only after matching. */}}
{{- define "ksm.resources" -}}
{{- $kind := index . 0 -}}
{{- $resource := index . 1 -}}
{{- $sizing := index . 2 -}}
{{- $source := `job="kubernetes-pods",namespace="chomage-kube-state-metrics"` -}}
{{- $filter := printf `%s,resource="%s"` $source $resource -}}
{{- if $sizing -}}
{{- $filter = printf `%s,container=~"$container"` $filter -}}
{{- end -}}
max by (node, namespace, pod, container, resource) (
  (
    kube_pod_container_resource_{{ $kind }}{ {{ $filter }} }
    or (
      kube_pod_init_container_resource_{{ $kind }}{ {{ $filter }} }
      and on(uid,container) kube_pod_init_container_info{ {{ $source }},restart_policy="Always"}
    )
  ) * on(uid) group_left(node, namespace, pod)
  max by (node, uid, namespace, pod) (
    label_replace(label_replace(
      kube_pod_info{ {{ $source }},node!="",node=~"$node",exported_namespace!="",exported_pod!=""{{ if $sizing }},exported_namespace=~"$namespace",exported_pod=~"$pod"{{ end }}}
      and on(uid) (kube_pod_status_phase{ {{ $source }},phase=~"Running|Pending"} == 1),
      "namespace", "$1", "exported_namespace", "(.+)"),
      "pod", "$1", "exported_pod", "(.+)")
  )
)
{{- end -}}

{{/* A range alone can still include a terminated container. Use the
latest two samples until the live counter has a five-minute history. */}}
{{- define "ksm.cpuUsage" -}}
{{- $cpu := `container_cpu_usage_seconds_total{job="cadvisor",node=~"$node",namespace=~"$namespace",pod=~"$pod",container=~"$container",container!="",container!="POD",pod!=""}` -}}
sum by (node, namespace, pod, container) (
  ((rate({{ $cpu }}[5m]) and {{ $cpu }} offset 5m) or irate({{ $cpu }}[5m]))
  and {{ $cpu }}
)
{{- end -}}
