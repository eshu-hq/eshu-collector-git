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
	bearerPattern        = regexp.MustCompile(`(?i)\b(bearer|basic|token|digest)\s+[^\s'"]+`)
	keyValuePattern      = regexp.MustCompile(`([A-Za-z0-9_.\-]+)(\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s'",&]+)`)
	bareUserinfoPattern  = regexp.MustCompile(`[^\s/@'":]+:[^\s/@'"]+@[^\s'"]+`)
	redactedURLMarker    = "[redacted-url]"
	redactedValueMarker  = "REDACTED"
	trailingPunctPattern = regexp.MustCompile(`[),.;]+$`)
)

// redactCredentials removes URL userinfo, sensitive query parameters,
// auth-scheme credential tokens, and credential key/value assignments
// (quoted or unquoted) from one diagnostic line.
func redactCredentials(line string) string {
	line = urlTokenPattern.ReplaceAllStringFunc(line, sanitizeURLToken)
	line = bareUserinfoPattern.ReplaceAllStringFunc(line, func(token string) string {
		if at := strings.LastIndex(token, "@"); at >= 0 {
			return redactedValueMarker + "@" + token[at+1:]
		}
		return redactedValueMarker
	})
	line = bearerPattern.ReplaceAllString(line, "$1 "+redactedValueMarker)
	line = keyValuePattern.ReplaceAllStringFunc(line, func(pair string) string {
		parts := keyValuePattern.FindStringSubmatch(pair)
		if len(parts) != 3 || !collector.IsSensitiveKeyName(parts[1]) {
			return pair
		}
		return parts[1] + parts[2] + redactedValueMarker
	})
	return line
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
