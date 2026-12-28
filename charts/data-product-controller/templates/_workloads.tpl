{{- /*
Parts every workload shares. Those that take a workload expect a dict with
"root" (the chart context), "component" and, where it is named, "name".
*/ -}}

{{- define "data-product-controller.selectorLabels" -}}
app.kubernetes.io/name: data-product-controller
app.kubernetes.io/instance: {{ .root.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "data-product-controller.workloadMetadata" -}}
name: {{ .name }}
namespace: {{ .root.Release.Namespace }}
labels:
  {{- include "data-product-controller.labels" .root | nindent 2 }}
  app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- /* An identity for Pods that never call the Kubernetes API. */ -}}
{{- define "data-product-controller.isolatedServiceAccount" -}}
apiVersion: v1
kind: ServiceAccount
metadata:
  {{- include "data-product-controller.workloadMetadata" . | nindent 2 }}
automountServiceAccountToken: false
{{- end -}}

{{- /* Pass true when the Pod mounts Secrets, so its group can read them. */ -}}
{{- define "data-product-controller.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
{{- if . }}
fsGroup: 65532
{{- end }}
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "data-product-controller.containerSecurityContext" -}}
allowPrivilegeEscalation: false
runAsNonRoot: true
capabilities:
  drop: [ALL]
readOnlyRootFilesystem: true
{{- end -}}

{{- /* Allows Pods with the given "labels" to reach the named "port". */ -}}
{{- define "data-product-controller.ingressFromPods" -}}
- from:
    - podSelector:
        matchLabels:
          {{- toYaml .labels | nindent 10 }}
  ports:
    - port: {{ .port }}
      protocol: TCP
{{- end -}}

{{- /* Lets a Pod with restricted egress still resolve names. */ -}}
{{- define "data-product-controller.dnsEgress" -}}
- to:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: kube-system
      podSelector:
        matchLabels:
          k8s-app: kube-dns
  ports:
    - port: 53
      protocol: UDP
    - port: 53
      protocol: TCP
{{- end -}}

{{- /*
A Deployment up to its containers. Also takes "replicas" and, for a Pod that
mounts Secrets, "readsSecrets".
*/ -}}
{{- define "data-product-controller.workloadUpToContainers" -}}
apiVersion: apps/v1
kind: Deployment
metadata:
  {{- include "data-product-controller.workloadMetadata" . | nindent 2 }}
spec:
  replicas: {{ .replicas }}
  selector:
    matchLabels:
      {{- include "data-product-controller.selectorLabels" . | nindent 6 }}
  template:
    metadata:
      labels:
        {{- include "data-product-controller.selectorLabels" . | nindent 8 }}
    spec:
      serviceAccountName: {{ .name }}
      automountServiceAccountToken: false
      securityContext:
        {{- include "data-product-controller.podSecurityContext" .readsSecrets | nindent 8 }}
{{- end -}}

{{- /*
Also takes "portName" and "port". Set "beforeReady" for a management port that
must answer while the Pod is not ready.
*/ -}}
{{- define "data-product-controller.workloadService" -}}
apiVersion: v1
kind: Service
metadata:
  {{- include "data-product-controller.workloadMetadata" . | nindent 2 }}
spec:
  type: ClusterIP
  {{- if .beforeReady }}
  publishNotReadyAddresses: true
  {{- end }}
  selector:
    {{- include "data-product-controller.selectorLabels" . | nindent 4 }}
  ports:
    - name: {{ .portName }}
      port: {{ .port }}
      targetPort: {{ .portName }}
{{- end -}}

{{- /* A NetworkPolicy that blocks both directions, up to its rules. */ -}}
{{- define "data-product-controller.networkPolicyUpToRules" -}}
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  {{- include "data-product-controller.workloadMetadata" . | nindent 2 }}
spec:
  podSelector:
    matchLabels:
      {{- include "data-product-controller.selectorLabels" . | nindent 6 }}
  policyTypes: [Ingress, Egress]
{{- end -}}

{{- define "data-product-controller.httpsProbes" -}}
readinessProbe:
  httpGet:
    path: /healthz
    port: https
    scheme: HTTPS
livenessProbe:
  httpGet:
    path: /healthz
    port: https
    scheme: HTTPS
{{- end -}}

{{- /* A volume with only the given "keys" of a Secret. Takes "name" and "secretName". */ -}}
{{- define "data-product-controller.secretVolume" -}}
- name: {{ .name }}
  secret:
    secretName: {{ .secretName | quote }}
    defaultMode: 0440
    items:
      {{- range .keys }}
      - key: {{ . }}
        path: {{ . }}
      {{- end }}
{{- end -}}

{{- /* For the release's own objects. Takes "root" and "name". */ -}}
{{- define "data-product-controller.releaseMetadata" -}}
name: {{ .name }}
namespace: {{ .root.Release.Namespace }}
annotations:
  checkov.io/skip1: CKV_K8S_21=Helm installs this resource into the tested release namespace.
labels:
  {{- include "data-product-controller.labels" .root | nindent 2 }}
{{- end -}}
