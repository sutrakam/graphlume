{{- define "graphlume.name" -}}
{{- if contains "graphlume" .Release.Name -}}{{ .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else -}}{{ printf "%s-graphlume" .Release.Name | trunc 63 | trimSuffix "-" }}{{- end -}}
{{- end -}}
{{- define "graphlume.labels" -}}
app.kubernetes.io/name: graphlume
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "graphlume.image" -}}
{{ .Values.image.repository }}:{{ .Values.image.tag | default .Chart.AppVersion }}
{{- end -}}
{{- define "graphlume.mounts" -}}
- { name: workspace, mountPath: /workspace }
- { name: home, mountPath: /home/graphlume }
- { name: tmp, mountPath: /tmp }
- { name: tokens, mountPath: /etc/graphlume, readOnly: true }
{{- end -}}
