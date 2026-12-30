// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"net/url"
	"strconv"
	"strings"
)

// ParseKCLModPackage extracts [package] name and version from a kcl.mod TOML
// manifest without introducing an external TOML dependency. Multiline
// triple-quoted strings are skipped so embedded lines cannot spoof section
// headers, and duplicate name/version keys fail closed.
func ParseKCLModPackage(content string) (name, version string) {
	inPackage := false
	multilineDelim := ""
	seenName := false
	seenVersion := false
	for _, rawLine := range strings.Split(content, "\n") {
		if multilineDelim != "" {
			if strings.Contains(rawLine, multilineDelim) {
				multilineDelim = ""
			}
			continue
		}
		line := strings.TrimSpace(stripTOMLInlineComment(rawLine))
		if line == "" {
			continue
		}
		if delim := unclosedTOMLMultilineDelim(line); delim != "" {
			multilineDelim = delim
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := strings.TrimSpace(line[1 : len(line)-1])
			inPackage = section == "package"
			continue
		}
		if !inPackage {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		parsed, ok := parseTOMLStringValue(strings.TrimSpace(val))
		if !ok {
			continue
		}
		switch key {
		case "name":
			if seenName {
				return "", ""
			}
			seenName = true
			name = strings.TrimSpace(parsed)
		case "version":
			if seenVersion {
				return "", ""
			}
			seenVersion = true
			version = strings.TrimSpace(parsed)
		}
	}
	return name, version
}

func unclosedTOMLMultilineDelim(line string) string {
	for _, delim := range []string{`"""`, `'''`} {
		if strings.Count(line, delim)%2 == 1 {
			return delim
		}
	}
	return ""
}

func stripTOMLInlineComment(line string) string {
	inSingle := false
	inDouble := false
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble && c == '\\' {
			escaped = true
			continue
		}
		switch c {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

func parseTOMLStringValue(raw string) (string, bool) {
	if len(raw) < 2 {
		return "", false
	}
	switch raw[0] {
	case '"':
		unq, err := strconv.Unquote(raw)
		if err != nil {
			return "", false
		}
		return unq, true
	case '\'':
		if raw[len(raw)-1] != '\'' {
			return "", false
		}
		inner := raw[1 : len(raw)-1]
		if strings.ContainsRune(inner, '\'') {
			return "", false
		}
		return inner, true
	default:
		return "", false
	}
}

// ParseExternalKCLArtifact extracts the artifact basename and optional version
// tag from a sanitized external KCL reference (oci://, http(s)://, ssh://,
// git::, or SCP git@host:path). Returns ok=false when no path segment exists.
func ParseExternalKCLArtifact(ref string) (artifactName, artifactTag string, ok bool) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return "", "", false
	}
	trimmed = strings.TrimPrefix(trimmed, "git::")
	if idx := strings.IndexAny(trimmed, "?#"); idx >= 0 {
		trimmed = trimmed[:idx]
	}

	var refPath string
	if strings.HasPrefix(trimmed, "git@") && !strings.Contains(trimmed, "://") {
		_, after, found := strings.Cut(trimmed, ":")
		if !found {
			return "", "", false
		}
		refPath = after
	} else {
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" {
			return "", "", false
		}
		refPath = parsed.Path
	}

	// Strip go-getter //subdir suffix (e.g. repo.git//kcl -> repo.git).
	if idx := strings.Index(strings.TrimPrefix(refPath, "/"), "//"); idx >= 0 {
		refPath = strings.TrimPrefix(refPath, "/")[:idx]
	}
	refPath = strings.TrimRight(refPath, "/")
	if refPath == "" {
		return "", "", false
	}
	lastSlash := strings.LastIndex(refPath, "/")
	base := refPath
	if lastSlash >= 0 {
		base = refPath[lastSlash+1:]
	}
	if base == "" {
		return "", "", false
	}

	// Strip trailing OCI digest before splitting optional :tag.
	if at := strings.IndexByte(base, '@'); at >= 0 {
		base = base[:at]
	}
	if colon := strings.LastIndexByte(base, ':'); colon >= 0 {
		artifactTag = strings.TrimSpace(base[colon+1:])
		base = base[:colon]
	}
	base = strings.TrimSuffix(base, ".git")
	base = strings.TrimSpace(base)
	if base == "" {
		return "", "", false
	}
	return base, artifactTag, true
}

// KCLArtifactMatchesPackage reports whether an external KCL artifact basename
// matches a kcl.mod [package] name (case-insensitively, either exact or after
// stripping a leading "kcl-" prefix from the artifact basename).
func KCLArtifactMatchesPackage(artifactName, packageName string) bool {
	artifact := strings.TrimSpace(artifactName)
	pkg := strings.TrimSpace(packageName)
	if artifact == "" || pkg == "" {
		return false
	}
	if strings.EqualFold(artifact, pkg) {
		return true
	}
	if len(artifact) > 4 && strings.EqualFold(artifact[:4], "kcl-") {
		return strings.EqualFold(artifact[4:], pkg)
	}
	return false
}

// HasKCLVersionDrift reports whether both an external reference tag and a
// kcl.mod version are non-empty and differ after stripping an optional leading
// "v" prefix.
func HasKCLVersionDrift(refTag, modVersion string) bool {
	tag := normalizeKCLVersion(refTag)
	mod := normalizeKCLVersion(modVersion)
	if tag == "" || mod == "" {
		return false
	}
	return !strings.EqualFold(tag, mod)
}

func normalizeKCLVersion(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 1 && (trimmed[0] == 'v' || trimmed[0] == 'V') {
		return trimmed[1:]
	}
	return trimmed
}
