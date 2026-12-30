// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package shape

import "strings"

var excludedCrossplaneDirSegments = map[string]struct{}{
	"testdata":     {},
	"tests":        {},
	"test":         {},
	"examples":     {},
	"example":      {},
	"__fixtures__": {},
}

// isExcludedCrossplanePath matches eshu's crossplanepath.IsExcludedPath rule
// (including singular "test" and "example" directory segments per #26 /
// eshu#13587) so fixture, example, and Kustomize patch manifests are never
// materialized as CrossplaneXRD or CrossplaneComposition content entities.
func isExcludedCrossplanePath(relativePath string) bool {
	normalized := strings.TrimSpace(strings.ReplaceAll(relativePath, `\`, "/"))
	for {
		switch {
		case strings.HasPrefix(normalized, "./"):
			normalized = strings.TrimPrefix(normalized, "./")
		case strings.HasPrefix(normalized, "/"):
			normalized = strings.TrimPrefix(normalized, "/")
		default:
			goto doneStrip
		}
	}
doneStrip:
	if normalized == "" {
		return false
	}

	segments := strings.Split(normalized, "/")
	for i := 0; i < len(segments)-1; i++ {
		if _, excluded := excludedCrossplaneDirSegments[strings.ToLower(segments[i])]; excluded {
			return true
		}
	}

	base := strings.ToLower(segments[len(segments)-1])
	return strings.HasSuffix(base, "-patch.yaml") || strings.HasSuffix(base, "-patch.yml")
}
