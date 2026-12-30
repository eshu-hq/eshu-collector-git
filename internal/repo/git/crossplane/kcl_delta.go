// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"bytes"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-parser/shared"
)

// WithDeltaKCLCompanions expands a delta snapshot's file set and delta
// relative-path list whenever any changed or deleted delta path touches an
// indexable co-located kcl/ module input (kcl.mod or non-test *.k outside
// excluded directories).
//
// Candidate YAML files are pre-filtered to bounded files referencing both
// Composition and KCL (matching eshu-parser's case-insensitive kcl/KCLInput
// pipeline-step rule) so root kcl/ edits never re-emit unrelated workflows,
// Helm values, or oversize YAML files.
func WithDeltaKCLCompanions(
	repoPath string,
	deltaRelativePaths []string,
	deltaFiles []discovery.FileWithSize,
	fullFiles []discovery.FileWithSize,
) ([]discovery.FileWithSize, []string) {
	if repoPath == "" || len(deltaRelativePaths) == 0 || len(fullFiles) == 0 {
		return deltaFiles, deltaRelativePaths
	}
	rootTouched, parentDirs := touchedKCLParentDirs(deltaRelativePaths)
	if !rootTouched && len(parentDirs) == 0 {
		return deltaFiles, deltaRelativePaths
	}

	existingFilePaths := make(map[string]struct{}, len(deltaFiles))
	for _, f := range deltaFiles {
		existingFilePaths[f.Path] = struct{}{}
	}
	existingRelPaths := make(map[string]struct{}, len(deltaRelativePaths))
	for _, rel := range deltaRelativePaths {
		existingRelPaths[rel] = struct{}{}
	}

	var addedFiles []discovery.FileWithSize
	var addedRels []string
	for _, candidate := range fullFiles {
		if !isYAMLFilePath(candidate.Path) {
			continue
		}
		rel, err := filepath.Rel(repoPath, candidate.Path)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(filepath.Clean(rel))
		if rel == "." || strings.HasPrefix(rel, "../") {
			continue
		}
		if !rootTouched {
			dir := path.Dir(rel)
			if dir == "." {
				dir = ""
			}
			if _, ok := parentDirs[dir]; !ok {
				continue
			}
		}
		if !looksLikeCrossplaneKCLComposition(candidate.Path) {
			continue
		}
		if _, exists := existingFilePaths[candidate.Path]; !exists {
			existingFilePaths[candidate.Path] = struct{}{}
			addedFiles = append(addedFiles, candidate)
		}
		if _, exists := existingRelPaths[rel]; !exists {
			existingRelPaths[rel] = struct{}{}
			addedRels = append(addedRels, rel)
		}
	}
	if len(addedFiles) == 0 && len(addedRels) == 0 {
		return deltaFiles, deltaRelativePaths
	}

	mergedFiles := make([]discovery.FileWithSize, 0, len(deltaFiles)+len(addedFiles))
	mergedFiles = append(mergedFiles, deltaFiles...)
	mergedFiles = append(mergedFiles, addedFiles...)
	sort.Slice(mergedFiles, func(i, j int) bool {
		return mergedFiles[i].Path < mergedFiles[j].Path
	})

	mergedRels := make([]string, 0, len(deltaRelativePaths)+len(addedRels))
	mergedRels = append(mergedRels, deltaRelativePaths...)
	mergedRels = append(mergedRels, addedRels...)
	sort.Strings(mergedRels)
	mergedRels = slices.Compact(mergedRels)
	return mergedFiles, mergedRels
}

func touchedKCLParentDirs(deltaRelativePaths []string) (rootTouched bool, parentDirs map[string]struct{}) {
	for _, raw := range deltaRelativePaths {
		normalized := path.Clean(strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "./"))
		normalized = strings.TrimPrefix(normalized, "/")
		if normalized == "" || normalized == "." {
			continue
		}
		base := strings.ToLower(path.Base(normalized))
		if base != "kcl.mod" && (!strings.HasSuffix(base, ".k") || strings.HasSuffix(base, "_test.k")) {
			continue
		}
		segments := strings.Split(normalized, "/")
		for i := 0; i < len(segments)-1; i++ {
			if segments[i] != "kcl" {
				continue
			}
			if hasExcludedKCLSubdir(segments[i+1 : len(segments)-1]) {
				continue
			}
			if i == 0 {
				rootTouched = true
				break
			}
			if parentDirs == nil {
				parentDirs = make(map[string]struct{})
			}
			parentDirs[strings.Join(segments[:i], "/")] = struct{}{}
		}
	}
	return rootTouched, parentDirs
}

func hasExcludedKCLSubdir(subSegments []string) bool {
	for _, seg := range subSegments {
		if strings.HasPrefix(seg, ".") {
			return true
		}
		if _, excluded := excludedKCLDirSegments[strings.ToLower(seg)]; excluded {
			return true
		}
	}
	return false
}

func looksLikeCrossplaneKCLComposition(filePath string) bool {
	body, ok := readBoundedFile(filePath, shared.SourceReadCap())
	if !ok {
		return false
	}
	return bytes.Contains(body, []byte("Composition")) && bytes.Contains(bytes.ToLower(body), []byte("kcl"))
}

func isYAMLFilePath(filePath string) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	return ext == ".yaml" || ext == ".yml"
}
