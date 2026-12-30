// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"net/url"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type kclModDocument struct {
	Package struct {
		Name    string `toml:"name"`
		Version string `toml:"version"`
	} `toml:"package"`
}

// ParseKCLModPackage extracts [package] name and version from a kcl.mod TOML
// manifest. Malformed TOML, duplicate keys, array-of-tables headers, and
// non-string fields fail closed to empty values.
func ParseKCLModPackage(content string) (name, version string) {
	if strings.TrimSpace(content) == "" {
		return "", ""
	}
	var doc kclModDocument
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return "", ""
	}
	return strings.TrimSpace(doc.Package.Name), strings.TrimSpace(doc.Package.Version)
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
