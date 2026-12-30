{{- define "yanetes.selector" -}}
app.kubernetes.io/name: yanetes
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "yanetes.labels" -}}
{{ include "yanetes.selector" . }}
app.kubernetes.io/version: {{ .Chart.Version | replace "+" "_" | quote }}
app.kubernetes.io/part-of: yanetes
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{- /* The API's name inside of the surrounding cluster. */}}
{{- define "yanetes.service" -}}
{{ .Release.Name }}.{{ .Release.Namespace }}.svc
{{- end }}

{{- /* A kubeconfig. Takes server, ca, user and token. */}}
{{- define "yanetes.kubeconfig" -}}
apiVersion: v1
kind: Config
clusters:
  - name: yanetes
    cluster:
      server: {{ .server }}
      certificate-authority-data: {{ .ca | b64enc }}
contexts:
  - name: yanetes
    context: {cluster: yanetes, user: {{ .user | quote }}, namespace: default}
current-context: yanetes
users:
  - name: {{ .user | quote }}
    user:
      token: {{ .token }}
{{- end }}

{{- define "yanetes.restricted" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities: {drop: [ALL]}
{{- end }}
