{{- /*
  golem.imagepullpolicy.validate returns the given pull policy, defaulting to IfNotPresent,
  and fails on anything Kubernetes would reject. Internal helper of the versions below.
*/ -}}
{{- define "golem.imagepullpolicy.validate" -}}
  {{- $policy := . | default "IfNotPresent" -}}
  {{- if not (has $policy (list "Always" "IfNotPresent" "Never")) -}}
    {{- fail (printf "golem.imagepullpolicy: invalid pullPolicy %q (expected Always, IfNotPresent or Never)" $policy) -}}
  {{- end -}}
  {{- $policy -}}
{{- end -}}

{{- /*
  golem.imagepullpolicy.v1 renders .Values.images.main.pullPolicy, defaulting to IfNotPresent.
  Parameter:
    $ - the top context

  Example usage
  imagePullPolicy: {{ template "golem.imagepullpolicy.v1" $ }}
*/ -}}
{{- define "golem.imagepullpolicy.v1" -}}
  {{- include "golem.imagepullpolicy.validate" (dig "images" "main" "pullPolicy" "" .Values.AsMap) -}}
{{- end -}}

{{- /*
  golem.imagepullpolicy.v2 renders the pullPolicy of the given image, defaulting to IfNotPresent.
  Parameters (a list):
    0 - the top context ($)
    1 - the image dictionary, e.g. $.Values.images.sidecar

  Example usage
  imagePullPolicy: {{ include "golem.imagepullpolicy.v2" (list $ $.Values.images.sidecar) }}
*/ -}}
{{- define "golem.imagepullpolicy.v2" -}}
  {{- $image := required "golem.imagepullpolicy.v2: the image dictionary is missing (expected .Values.images.<name>)" (index . 1) -}}
  {{- include "golem.imagepullpolicy.validate" $image.pullPolicy -}}
{{- end -}}
