// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit_test

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-sdk/collector"
)

var (
	urlTokenPattern      = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>` + "`" + `\\]+`)
	credentialURLPattern = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^/\s:@]+:[^/\s@]+@`)
	pemPrivateKeyPattern = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	awsAccessKeyPattern  = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)
	githubTokenPattern   = regexp.MustCompile(`\b(?:(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9_]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`)
	gitlabTokenPattern   = regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`)
	bearerTokenPattern   = regexp.MustCompile(`(?i)\bBearer\s+([^\s"']+)`)
	placeholderDomains   = []string{"example.test", "example.com", "example.org", "example.net"}
)

func validateProducerFixtureShareSafety(decoded any, enforcePlaceholderHosts bool) error {
	scrubbed := scrubClaimFencingToken(decoded)
	if err := collector.ValidateShareSafeKeys(scrubbed); err != nil {
		return fmt.Errorf("producer fixture share-safety check failed: %w", err)
	}
	return scanStringsForLeaks(decoded, "", enforcePlaceholderHosts)
}

func scrubClaimFencingToken(decoded any) any {
	root, ok := decoded.(map[string]any)
	if !ok {
		return decoded
	}
	rootCopy := make(map[string]any, len(root))
	for k, v := range root {
		rootCopy[k] = v
	}
	if claim, ok := rootCopy["claim"].(map[string]any); ok {
		claimCopy := make(map[string]any, len(claim))
		for k, v := range claim {
			if k != "fencing_token" {
				claimCopy[k] = v
			}
		}
		rootCopy["claim"] = claimCopy
	}
	return rootCopy
}

func scanStringsForLeaks(value any, path string, enforcePlaceholderHosts bool) error {
	switch typed := value.(type) {
	case string:
		return checkStringShareSafety(typed, path, enforcePlaceholderHosts)
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for k := range typed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			if err := scanStringsForLeaks(typed[k], childPath, enforcePlaceholderHosts); err != nil {
				return err
			}
		}
	case []any:
		for i, elem := range typed {
			if err := scanStringsForLeaks(elem, fmt.Sprintf("%s[%d]", path, i), enforcePlaceholderHosts); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkStringShareSafety(text, path string, enforcePlaceholderHosts bool) error {
	switch {
	case pemPrivateKeyPattern.MatchString(text):
		return fmt.Errorf("producer fixture contains a PEM private key indicator at %q", path)
	case awsAccessKeyPattern.MatchString(text):
		return fmt.Errorf("producer fixture contains an AWS access key indicator at %q", path)
	case githubTokenPattern.MatchString(text):
		return fmt.Errorf("producer fixture contains a GitHub token indicator at %q", path)
	case gitlabTokenPattern.MatchString(text):
		return fmt.Errorf("producer fixture contains a GitLab token indicator at %q", path)
	case hasNonRedactedBearerToken(text):
		return fmt.Errorf("producer fixture contains a non-redacted Bearer token at %q", path)
	case credentialURLPattern.MatchString(text):
		return fmt.Errorf("producer fixture contains a credential-bearing URL at %q", path)
	}
	for _, token := range urlTokenPattern.FindAllString(text, -1) {
		if err := checkURLToken(strings.TrimRight(token, ".,;)}"), path, enforcePlaceholderHosts); err != nil {
			return err
		}
	}
	return nil
}

func hasNonRedactedBearerToken(text string) bool {
	for _, match := range bearerTokenPattern.FindAllStringSubmatch(text, -1) {
		if len(match) < 2 {
			continue
		}
		cleaned := strings.ToLower(strings.TrimRight(match[1], ".,;)"))
		if cleaned != "redacted" && cleaned != "[redacted]" && cleaned != "<redacted>" &&
			!strings.HasPrefix(cleaned, "redacted:") && strings.Trim(cleaned, "*") != "" {
			return true
		}
	}
	return false
}

func checkURLToken(rawURL, path string, enforcePlaceholderHosts bool) error {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		lower := strings.ToLower(rawURL)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return fmt.Errorf("producer fixture contains a malformed HTTP(S) URL at %q", path)
		}
		return nil
	}
	if parsed.User != nil {
		return fmt.Errorf("producer fixture contains a credential-bearing URL at %q", path)
	}
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(parsed.Hostname())), ".")
	if isLoopbackOrUnspecifiedHost(host) {
		return fmt.Errorf("producer fixture contains a loopback or unspecified host URL (%s) at %q", host, path)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if enforcePlaceholderHosts && (scheme == "http" || scheme == "https") && !isPlaceholderHost(host) {
		return fmt.Errorf("producer fixture contains disallowed URL host %q at %q", host, path)
	}
	return nil
}

func isLoopbackOrUnspecifiedHost(host string) bool {
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	unmapped := addr.Unmap()
	return unmapped.IsLoopback() || unmapped.IsUnspecified()
}

func isPlaceholderHost(host string) bool {
	for _, root := range placeholderDomains {
		if host == root || strings.HasSuffix(host, "."+root) {
			return true
		}
	}
	return false
}
