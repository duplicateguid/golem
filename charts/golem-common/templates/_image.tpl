{{- /*
  golem.image.v1 renders a fully qualified image reference: [registry/]image:tag[@digest]
  Parameters (a list):
    0 - the top context ($)
    1 - the image dictionary, e.g. $.Values.images.main, with the keys
        image    (required) repository path, without the registry
        registry (optional) defaults to .Values.global.registry; omitted when neither is set. A trailing
                 slash is trimmed
        tag      (optional) a string (quote it in values files); defaults to .Chart.Version, with + replaced by _
        digest   (optional) appended as @digest

  Example usage
  image: {{ include "golem.image.v1" (list $ $.Values.images.main) }}
*/ -}}
{{- /*
  golem.image.tag returns the image tag: a string as is, an integer (from --set) as a string, and the
  chart version when unset. Other types fail, as a number from a values file has already lost its spelling
  (1.10 reads as 1.1). Internal helper of golem.image.v1.
  Parameters (a list): the tag, the chart version
*/ -}}
{{- define "golem.image.tag" -}}
  {{- $tag := index . 0 -}}
  {{- if or (kindIs "invalid" $tag) (eq (toString $tag) "") -}}
    {{- index . 1 | replace "+" "_" -}}
  {{- else if or (kindIs "string" $tag) (kindIs "int" $tag) (kindIs "int64" $tag) -}}
    {{- toString $tag -}}
  {{- else -}}
    {{- fail (printf "golem.image.v1: 'tag' must be a string, got a %s: quote it in the values file (tag: \"1.10\")" (kindOf $tag)) -}}
  {{- end -}}
{{- end -}}

{{- define "golem.image.v1" -}}
  {{- $top := index . 0 -}}
  {{- $image := required "golem.image.v1: the image dictionary is missing (expected .Values.images.<name>)" (index . 1) -}}
  {{- $repository := required "golem.image.v1: the image dictionary has no 'image' key" $image.image -}}
  {{- $global := $top.Values.global | default dict -}}
  {{- with ($image.registry | default $global.registry | default "" | trimSuffix "/") -}}{{ . }}/{{- end -}}
  {{- $repository }}:{{ include "golem.image.tag" (list $image.tag $top.Chart.Version) -}}
  {{- with $image.digest -}}@{{ . }}{{- end -}}
{{- end -}}
