{{- define "rootenv.validate" -}}
{{- if eq .Values.labs.namespace .Release.Namespace }}
{{- fail "labs.namespace must differ from the release namespace: labs must not run next to the platform" }}
{{- end }}
{{- if and .Values.route.enabled (not .Values.route.parentRefs) }}
{{- fail "route.parentRefs must name an existing Gateway when route.enabled is true" }}
{{- end }}
{{- end }}

{{/* Call with (dict "root" $ "name" "backend") */}}
{{- define "rootenv.labels" -}}
app: {{ .name }}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/part-of: rootenv
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
{{- end }}

{{- define "rootenv.image" -}}
{{- $image := .root.Values.image -}}
{{- index .root.Values.images .name | default (printf "%s/%s:%s" $image.registry .name $image.tag) -}}
{{- end }}

{{- define "rootenv.credentials" -}}
{{- .Values.credentials.existingSecret | default "rootenv-credentials" -}}
{{- end }}

{{/* Call with (dict "root" $ "env" "ADMIN_EMAIL" "key" "admin-email") */}}
{{- define "rootenv.credentialEnv" -}}
- name: {{ .env }}
  valueFrom:
    secretKeyRef:
      name: {{ include "rootenv.credentials" .root }}
      key: {{ .key }}
{{- end }}

{{/* The key that relay-exec logs in to virtual machines with; labenv-operator derives its public part. */}}
{{- define "rootenv.sshKeyVolume" -}}
- name: ssh-key
  secret:
    secretName: {{ .Values.labs.sshKeySecret | default "rootenv-ssh-key" }}
    defaultMode: 0440
{{- end }}

{{- define "rootenv.sshKeyMount" -}}
- name: ssh-key
  mountPath: /etc/rootenv-ssh
  readOnly: true
{{- end }}

{{/* Pod settings shared by all components. Call with (dict "root" $ "user" 65532) */}}
{{- define "rootenv.podSpec" -}}
{{- with .root.Values.image.pullSecrets }}
imagePullSecrets:
  {{- range . }}
  - name: {{ . }}
  {{- end }}
{{- end }}
enableServiceLinks: false
securityContext:
  runAsNonRoot: true
  runAsUser: {{ .user }}
  runAsGroup: {{ .user }}
  fsGroup: {{ .user }}
  seccompProfile:
    type: RuntimeDefault
{{- end }}

{{- define "rootenv.containerSecurity" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: [ALL]
{{- end }}

{{/* ServiceAccount with a Role in the labs namespace. Call with (dict "root" $ "name" "x" "rules" $rules) */}}
{{- define "rootenv.labsRole" -}}
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ .name }}
  labels:
    {{- include "rootenv.labels" . | nindent 4 }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata:
  name: {{ .name }}
  namespace: {{ .root.Values.labs.namespace }}
  labels:
    {{- include "rootenv.labels" . | nindent 4 }}
rules:
  {{- toYaml .rules | nindent 2 }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: {{ .name }}
  namespace: {{ .root.Values.labs.namespace }}
  labels:
    {{- include "rootenv.labels" . | nindent 4 }}
subjects:
  - kind: ServiceAccount
    name: {{ .name }}
    namespace: {{ .root.Release.Namespace }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: Role
  name: {{ .name }}
{{- end }}
