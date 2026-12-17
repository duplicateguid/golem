{{- define "smoke-lib.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
chart: {{ .Chart.Name }}-{{ .Chart.Version }}
chart/name: {{ .Chart.Name }}
chart/version: {{ .Chart.Version }}
{{- end -}}
