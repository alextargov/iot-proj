{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}
{{- define "name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* App images support immutable registry digests as well as release tags. */}}
{{- define "iot.image" -}}
{{- $name := required "image.name is required" .name -}}
{{- if .digest -}}
{{- printf "%s@%s" $name .digest -}}
{{- else -}}
{{- printf "%s:%s" $name (required "image.version is required (supply an immutable release tag or image.digest)" .version) -}}
{{- end -}}
{{- end -}}

{{- define "iot.requirePinnedImage" -}}
{{- if contains "@" .image -}}
{{- if not (regexMatch "@sha256:[a-f0-9]{64}$" .image) -}}
{{- fail (printf "%s requires a valid sha256 digest (64 lowercase hex characters)" .label) -}}
{{- end -}}
{{- else -}}
{{- if not (regexMatch ":[^/:@]+$" .image) -}}
{{- fail (printf "%s requires an explicit immutable tag or sha256 digest" .label) -}}
{{- end -}}
{{- if regexMatch ":(latest|main|master|dev|development|stable|edge|nightly|[0-9]+|[0-9]+-.*)$" .image -}}
{{- fail (printf "%s must use an immutable release tag or sha256 digest, not a rolling tag" .label) -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "iot.requireResources" -}}
{{- range $kind := list "requests" "limits" -}}
{{- range $resource := list "cpu" "memory" -}}
{{- $value := required (printf "%s.resources.%s.%s is required in production" $.label $kind $resource) (index (default dict (index $.resources $kind)) $resource) -}}
{{- if or (hasPrefix "-" ($value | toString)) (regexMatch "^0([.]0+)?([a-zA-Z]+)?$" ($value | toString)) -}}
{{- fail (printf "%s.resources.%s.%s must be positive" $.label $kind $resource) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "iot.requireRestrictedSecurity" -}}
{{- if or (not .pod.runAsNonRoot) (le (int .pod.runAsUser) 0) (ne (dig "seccompProfile" "type" "" .pod) "RuntimeDefault") -}}
{{- fail (printf "%s requires non-root runAsUser and RuntimeDefault pod seccomp in production" .label) -}}
{{- end -}}
{{- if or (not (hasKey .container "allowPrivilegeEscalation")) .container.allowPrivilegeEscalation (not .container.readOnlyRootFilesystem) (not (has "ALL" (dig "capabilities" "drop" (list) .container))) -}}
{{- fail (printf "%s requires allowPrivilegeEscalation=false, readOnlyRootFilesystem=true and drop ALL capabilities in production" .label) -}}
{{- end -}}
{{- if or .container.privileged (and (hasKey .container "runAsNonRoot") (not .container.runAsNonRoot)) (and (hasKey .container "runAsUser") (le (int .container.runAsUser) 0)) (dig "capabilities" "add" (list) .container) -}}
{{- fail (printf "%s forbids privileged containers, root user overrides and added capabilities in production" .label) -}}
{{- end -}}
{{- if and (hasKey .container "seccompProfile") (ne (dig "seccompProfile" "type" "" .container) "RuntimeDefault") -}}
{{- fail (printf "%s forbids overriding RuntimeDefault seccomp in production" .label) -}}
{{- end -}}
{{- end -}}

{{- define "iot.requireProbe" -}}
{{- $probe := required (printf "%s is required in production" .label) .probe -}}
{{- $handlers := 0 -}}
{{- range $handler := list "exec" "httpGet" "tcpSocket" "grpc" -}}
{{- if index $probe $handler -}}
{{- $handlers = add $handlers 1 -}}
{{- end -}}
{{- end -}}
{{- if ne (int $handlers) 1 -}}
{{- fail (printf "%s requires exactly one exec/httpGet/tcpSocket/grpc handler (remove inherited handlers with null)" .label) -}}
{{- end -}}
{{- range $field := list "periodSeconds" "timeoutSeconds" "failureThreshold" -}}
{{- if and (hasKey $probe $field) (le (int (index $probe $field)) 0) -}}
{{- fail (printf "%s.%s must be positive" $.label $field) -}}
{{- end -}}
{{- end -}}
{{- end -}}
 {{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
*/}}
{{- define "fullname" -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- printf "%s" $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
