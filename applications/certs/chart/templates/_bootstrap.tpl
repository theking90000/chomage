{{- define "certs.bootstrap" -}}
{{- if not (regexMatch "^https://[^/ ]+" .Values.server) }}{{ fail "server must be an HTTPS ACME directory URL" }}{{ end -}}
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: chomage-certs-bootstrap
  namespace: {{ .Release.Namespace }}
spec:
  selfSigned: {}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: chomage-certs-ca
  namespace: {{ .Release.Namespace }}
spec:
  isCA: true
  commonName: chomage-certs-ca
  duration: 87600h
  secretName: chomage-certs-ca
  issuerRef:
    group: cert-manager.io
    kind: Issuer
    name: chomage-certs-bootstrap
---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: chomage-certs-ca
  namespace: {{ .Release.Namespace }}
spec:
  ca:
    secretName: chomage-certs-ca
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: chomage-certs-solver
  namespace: {{ .Release.Namespace }}
spec:
  secretName: chomage-certs-solver
  dnsNames:
    - chomage-certs-solver.{{ .Release.Namespace }}.svc
  issuerRef:
    group: cert-manager.io
    kind: Issuer
    name: chomage-certs-ca
---
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: chomage-certs
spec:
  acme:
    email: {{ required "set email to the ACME account contact" .Values.email | quote }}
    server: {{ .Values.server | quote }}
    privateKeySecretRef:
      name: chomage-certs-account-{{ .Values.server | sha256sum | trunc 16 }}
    solvers:
      - dns01:
          webhook:
            groupName: acme.chomage.dev
            solverName: dnsbinding
{{- end }}
