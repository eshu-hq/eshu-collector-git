// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeowners

import "strings"

// Rule is one parsed CODEOWNERS pattern-to-owners mapping: a single
// non-comment, non-blank, non-section rule line that declares at least one
// owner.
type Rule struct {
	// Pattern is the rule line's glob pattern (its first whitespace-separated
	// token), for example "*.go" or "/services/payments/".
	Pattern string
	// Owners lists the rule line's owner tokens verbatim, in file order.
	Owners []string
	// OrderIndex is this rule's 0-based position among the EMITTED rule lines
	// only — comments, blank lines, section headers, and pattern-only lines
	// (dropped for carrying no ownership claim) do not consume an index. A
	// consumer resolving ownership for a path sorts by OrderIndex and takes
	// the highest match, per CODEOWNERS' last-match-wins resolution.
	OrderIndex int
}

// Parse reads one CODEOWNERS file body and returns its rules in file order.
//
// Parse follows GitHub's documented CODEOWNERS syntax with extensions for ';'
// comments, trailing '#' or ';' comment tokens, and filtering non-owner tokens
// (https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/customizing-your-repository/about-code-owners):
//
//   - Blank lines (including whitespace-only lines) are ignored.
//   - A line whose first non-whitespace character is '#' or ';' is a
//     whole-line comment and is ignored.
//   - A line whose first non-whitespace characters are "[" or "^[" is a
//     CODEOWNERS section header (GitHub's optional-section-with-minimum-
//     approvers feature). Section membership and per-section approval counts
//     are out of scope for this parser: a section header line, including one
//     that carries default owners on the same line, is treated as a non-rule
//     and skipped entirely rather than partially interpreted.
//   - Every other non-blank line is a rule line: whitespace-separated tokens
//     where the first token is the glob pattern and the remaining tokens are
//     owner candidates. Owner scanning stops at a trailing '#' or ';' comment
//     token, and only valid owner tokens ("@user", "@org/team", or an email
//     address) are retained verbatim; non-owner prose tokens are ignored.
//   - A rule line with zero valid owner tokens carries no ownership claim
//     (including GitHub's pattern-only default-removal form and unprefixed
//     prose lines), so Parse drops it without consuming an OrderIndex.
//
// CRLF line endings are normalized transparently: the trailing '\r' of a
// CRLF-terminated line is trimmed before the comment/section/rule checks
// above run.
func Parse(body string) []Rule {
	var rules []Rule
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if isCommentLine(trimmed) {
			continue
		}
		if isSectionHeaderLine(trimmed) {
			continue
		}

		tokens := strings.Fields(trimmed)
		if len(tokens) < 2 {
			// A pattern with no owner tokens carries no ownership claim
			// (GitHub uses this shape to remove default ownership), so it is
			// not emitted as a rule.
			continue
		}

		owners := validOwnerTokens(tokens[1:])
		if len(owners) == 0 {
			continue
		}

		rules = append(rules, Rule{
			Pattern:    tokens[0],
			Owners:     owners,
			OrderIndex: len(rules),
		})
	}
	return rules
}

func isCommentLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";")
}

// isSectionHeaderLine reports whether a trimmed line opens a CODEOWNERS
// section ("[Section-name]" or the optional-section form
// "^[Section-name][2]"). GitHub's sections feature is out of scope for this
// parser (see Parse's doc comment); this predicate only recognizes the header
// shape so Parse can skip it as a non-rule.
func isSectionHeaderLine(trimmed string) bool {
	return strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "^[")
}

func validOwnerTokens(candidates []string) []string {
	var owners []string
	for _, token := range candidates {
		if isCommentLine(token) {
			break
		}
		if isValidOwnerToken(token) {
			owners = append(owners, token)
		}
	}
	return owners
}

func isValidOwnerToken(token string) bool {
	if token == "" {
		return false
	}
	if strings.HasPrefix(token, "@") {
		return isValidHandleOwner(token[1:])
	}
	return isValidEmailOwner(token)
}

func isValidHandleOwner(handle string) bool {
	if handle == "" || strings.Contains(handle, "@") {
		return false
	}
	for _, segment := range strings.Split(handle, "/") {
		if !isValidHandleSegment(segment) {
			return false
		}
	}
	return true
}

func isValidHandleSegment(segment string) bool {
	if segment == "" {
		return false
	}
	hasAlphaNum := false
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		switch {
		case isASCIIAlphaNum(c):
			hasAlphaNum = true
		case c == '-' || c == '_' || c == '.':
		default:
			return false
		}
	}
	return hasAlphaNum
}

func isValidEmailOwner(token string) bool {
	localPart, domain, ok := strings.Cut(token, "@")
	if !ok || localPart == "" || domain == "" || strings.Contains(domain, "@") {
		return false
	}
	if !isValidEmailLocalPart(localPart) {
		return false
	}
	return isValidEmailDomain(domain)
}

func isValidEmailLocalPart(localPart string) bool {
	if strings.HasPrefix(localPart, ".") || strings.HasSuffix(localPart, ".") || strings.Contains(localPart, "..") {
		return false
	}
	hasAlphaNum := false
	for i := 0; i < len(localPart); i++ {
		c := localPart[i]
		switch {
		case isASCIIAlphaNum(c):
			hasAlphaNum = true
		case c == '.' || c == '_' || c == '+' || c == '-' || c == '%':
		default:
			return false
		}
	}
	return hasAlphaNum
}

func isValidEmailDomain(domain string) bool {
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" {
			return false
		}
		if !isASCIIAlphaNum(label[0]) || !isASCIIAlphaNum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !isASCIIAlphaNum(c) && c != '-' {
				return false
			}
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		if isASCIIAlpha(tld[i]) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isASCIIAlphaNum(c byte) bool {
	return isASCIIAlpha(c) || (c >= '0' && c <= '9')
}
