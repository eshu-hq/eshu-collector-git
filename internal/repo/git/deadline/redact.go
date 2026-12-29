// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadline

import (
	"regexp"
	"strings"

	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

// Credential scrubbing for git diagnostics. Git stderr and wrapped errors can
// embed clone URLs with userinfo, token query parameters, or credential
// assignments; none of that may reach logs or span events. Scrubbing is
// fail-closed: anything that looks like a credential is replaced, and a URL
// that cannot be sanitized collapses to a marker.
var (
	urlTokenPattern      = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s'"]+`)
	bearerPattern        = regexp.MustCompile(`(?i)\b(bearer|basic|token|digest)\s+(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s'"]+)`)
	keyValuePattern      = regexp.MustCompile(`(?:"([A-Za-z0-9_.\-]+)"|'([A-Za-z0-9_.\-]+)'|([A-Za-z0-9_.\-]+))(\s*[:=]\s*)(?:"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|[^\s'",&]+)`)
	bareUserinfoPattern  = regexp.MustCompile(`[^\s/@'":]+:[^\s/@'"]+@[^\s'"]+`)
	redactedURLMarker    = "[redacted-url]"
	redactedValueMarker  = "REDACTED"
	trailingPunctPattern = regexp.MustCompile(`[),.;]+$`)
)

// redactCredentials removes URL userinfo, sensitive query parameters,
// auth-scheme credential tokens, and credential key/value assignments
// (quoted or unquoted, including JSON-quoted keys) from one diagnostic line.
func redactCredentials(line string) string {
	line = urlTokenPattern.ReplaceAllStringFunc(line, sanitizeURLToken)
	line = bareUserinfoPattern.ReplaceAllStringFunc(line, func(token string) string {
		if at := strings.LastIndex(token, "@"); at >= 0 {
			return redactedValueMarker + "@" + token[at+1:]
		}
		return redactedValueMarker
	})
	line = bearerPattern.ReplaceAllString(line, "$1 "+redactedValueMarker)
	line = redactKeyValues(line)
	return line
}

// redactKeyValues scrubs sensitive key/value assignments while advancing only
// past non-sensitive key+separator prefixes so a leading label such as
// "fatal: " or "error: " cannot swallow a nested sensitive assignment.
func redactKeyValues(line string) string {
	var out strings.Builder
	for pos := 0; pos < len(line); {
		idx := keyValuePattern.FindStringSubmatchIndex(line[pos:])
		if idx == nil {
			out.WriteString(line[pos:])
			break
		}
		matchEnd := pos + idx[1]
		sepEnd := pos + idx[9]
		key := matchedKeyName(line[pos:], idx)
		if isSensitiveKey(key) {
			out.WriteString(line[pos:sepEnd])
			out.WriteString(redactedValueMarker)
			pos = matchEnd
			continue
		}
		out.WriteString(line[pos:sepEnd])
		pos = sepEnd
	}
	return out.String()
}

// matchedKeyName returns the unquoted key name captured by keyValuePattern.
func matchedKeyName(s string, idx []int) string {
	for _, group := range []int{2, 4, 6} {
		if idx[group] >= 0 && idx[group+1] >= 0 {
			return s[idx[group]:idx[group+1]]
		}
	}
	return ""
}

// isSensitiveKey reports whether key names a credential field or auth scheme
// whose assigned value must be scrubbed from diagnostic lines.
func isSensitiveKey(key string) bool {
	if collector.IsSensitiveKeyName(key) {
		return true
	}
	switch strings.ToLower(key) {
	case "basic", "bearer", "digest", "token":
		return true
	default:
		return false
	}
}

// sanitizeURLToken sanitizes one URL-shaped token, preserving any trailing
// sentence punctuation the regex swept in.
func sanitizeURLToken(token string) string {
	trailing := trailingPunctPattern.FindString(token)
	core := strings.TrimSuffix(token, trailing)
	cleaned := urlredact.SanitizeURL(core)
	if cleaned == "" {
		cleaned = redactedURLMarker
	}
	return cleaned + trailing
}
