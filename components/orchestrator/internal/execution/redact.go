package execution

import (
	"regexp"
	"strings"
)

var privateMaterial = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*(?:PRIVATE KEY|CERTIFICATE)-----.*?(?:-----END [A-Z ]*(?:PRIVATE KEY|CERTIFICATE)-----|$)`)
var jwtMaterial = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`)
var authorizationMaterial = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[a-z0-9._~+/-]+=*`)
var sensitiveLine = regexp.MustCompile(`(?i)(authorization\s*[:=]|\b(?:auth|password|passwd|secret|token|access[_-]?token|refresh[_-]?token|private[_-]?key|api[_-]?key|client[_-]?secret|credential|communication[_-]?token)\b\s*["']?\s*[:=]|https?://[^/\s]+:[^/\s]+@)`)

// Redact is defense in depth, not a license for widget code to log credentials.
// Logs are also role-gated and tenant-scoped; no Kubernetes Secrets are read.
func Redact(output string) string {
	output = privateMaterial.ReplaceAllString(output, "[REDACTED KEY/CERTIFICATE]")
	output = jwtMaterial.ReplaceAllString(output, "[REDACTED TOKEN]")
	output = authorizationMaterial.ReplaceAllString(output, "[REDACTED AUTH]")
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if sensitiveLine.MatchString(line) {
			lines[i] = "[REDACTED SENSITIVE LINE]"
		}
	}
	return strings.Join(lines, "\n")
}
