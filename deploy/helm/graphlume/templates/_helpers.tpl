{{- define "graphlume.name" -}}{{ .Release.Name }}-graphlume{{- end -}}
{{- define "graphlume.labels" -}}
app.kubernetes.io/name: graphlume
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
