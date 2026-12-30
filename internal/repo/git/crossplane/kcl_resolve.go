// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
	"github.com/eshu-hq/eshu-parser/shared"
	esyaml "github.com/eshu-hq/eshu-parser/yaml"
)

const (
	maxKCLModBytes         = 64 * 1024
	maxKCLScanFiles        = 256
	maxKCLModuleTotalBytes = 4 * 1024 * 1024
)

var excludedKCLDirSegments = map[string]struct{}{
	"testdata":     {},
	"tests":        {},
	"test":         {},
	"examples":     {},
	"example":      {},
	"__fixtures__": {},
}

type kclModuleSummary struct {
	loaded        bool
	packageName   string
	version       string
	resourceNames []string
}

// EnrichKCLCompositions resolves co-located in-repo kcl/ modules for
// Pipeline-mode Crossplane Compositions whose function-kcl steps reference
// external KCL artifacts (for example oci://... or git::...).
//
// Matching is fail-closed: a kcl/ directory is admitted only when its kcl.mod
// resolves inside the repository root, declares a [package] name matching the
// external artifact basename (exact or without a leading "kcl-" prefix), and
// yields at least one static composition-resource-name from bounded non-test
// *.k files. Both parsedFiles (file facts) and shapeFiles (content_entity
// facts) are updated in lockstep before shape.Materialize runs. If ctx is
// cancelled, resolution stops immediately without caching or mutating partial
// results and returns ctx.Err().
func EnrichKCLCompositions(
	ctx context.Context,
	repoPath string,
	shapeFiles []shape.File,
	parsedFiles []map[string]any,
	logger *slog.Logger,
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if repoPath == "" || len(parsedFiles) == 0 {
		return nil
	}
	if !hasAnyExternalKCLComposition(parsedFiles) {
		return nil
	}

	realRepoRoot := canonicalRepoRoot(repoPath)
	cache := make(map[string]kclModuleSummary)
	enrichedComps := 0
	addedResources := 0
	driftComps := 0

	for fileIdx, parsed := range parsedFiles {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, _ := parsed["crossplane_compositions"].([]map[string]any)
		if len(rows) == 0 {
			continue
		}
		compAbsPath, _ := parsed["path"].(string)
		compAbsPath = strings.TrimSpace(compAbsPath)
		if compAbsPath == "" {
			continue
		}
		candidateDirs := candidateKCLModuleDirs(repoPath, compAbsPath)
		var shapeEntities []shape.Entity
		if fileIdx < len(shapeFiles) {
			shapeEntities = shapeFiles[fileIdx].EntityBuckets["crossplane_compositions"]
		}

		for rowIdx, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			sources := kclSourcesFromRow(row)
			if len(sources) == 0 {
				continue
			}
			resolvedNames, versionDrift, err := resolveCompositionKCLResources(
				ctx,
				realRepoRoot,
				candidateDirs,
				sources,
				cache,
				logger,
			)
			if err != nil {
				return err
			}
			if len(resolvedNames) == 0 {
				continue
			}

			existingStr, _ := row["resource_names"].(string)
			existing := splitCommaResourceNames(existingStr)
			hadExisting := len(existing) > 0
			merged := mergeSortedUniqueNames(existing, resolvedNames)
			resourceSource := "in_repo_kcl"
			if hadExisting {
				resourceSource = "inline_and_in_repo_kcl"
			}
			joined := strings.Join(merged, ",")

			row["resource_names"] = joined
			row["resource_count"] = len(merged)
			row["resource_source"] = resourceSource
			if versionDrift {
				row["kcl_version_drift"] = true
				driftComps++
			}
			enrichedComps++
			if delta := len(merged) - len(existing); delta > 0 {
				addedResources += delta
			}

			rowName, _ := row["name"].(string)
			if rowIdx < len(shapeEntities) && shapeEntities[rowIdx].Name == strings.TrimSpace(rowName) {
				if shapeEntities[rowIdx].Metadata == nil {
					shapeEntities[rowIdx].Metadata = make(map[string]any)
				}
				shapeEntities[rowIdx].Metadata["resource_names"] = joined
				shapeEntities[rowIdx].Metadata["resource_count"] = len(merged)
				shapeEntities[rowIdx].Metadata["resource_source"] = resourceSource
				if versionDrift {
					shapeEntities[rowIdx].Metadata["kcl_version_drift"] = true
				}
			}
		}
	}

	if enrichedComps > 0 && logger != nil {
		logger.InfoContext(
			ctx,
			"resolved co-located Crossplane KCL compositions",
			slog.Int("enriched_composition_count", enrichedComps),
			slog.Int("added_resource_count", addedResources),
			slog.Int("version_drift_count", driftComps),
		)
	}
	return nil
}

func hasAnyExternalKCLComposition(parsedFiles []map[string]any) bool {
	for _, parsed := range parsedFiles {
		rows, _ := parsed["crossplane_compositions"].([]map[string]any)
		for _, row := range rows {
			if len(kclSourcesFromRow(row)) > 0 {
				return true
			}
		}
	}
	return false
}

func kclSourcesFromRow(row map[string]any) []string {
	switch typed := row["kcl_sources"].(type) {
	case []string:
		return typed
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func canonicalRepoRoot(repoPath string) string {
	absRoot, err := filepath.Abs(repoPath)
	if err != nil {
		absRoot = filepath.Clean(repoPath)
	}
	if resolved, err := filepath.EvalSymlinks(absRoot); err == nil {
		return resolved
	}
	return absRoot
}

func candidateKCLModuleDirs(repoPath, compositionPath string) []string {
	sibling := filepath.Clean(filepath.Join(filepath.Dir(compositionPath), "kcl"))
	root := filepath.Clean(filepath.Join(repoPath, "kcl"))
	if sibling == root {
		return []string{sibling}
	}
	return []string{sibling, root}
}

func resolveCompositionKCLResources(
	ctx context.Context,
	realRepoRoot string,
	candidateDirs []string,
	kclSources []string,
	cache map[string]kclModuleSummary,
	logger *slog.Logger,
) ([]string, bool, error) {
	var collected []string
	versionDrift := false
	for _, ref := range kclSources {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		artifactName, artifactTag, ok := ParseExternalKCLArtifact(ref)
		if !ok {
			continue
		}
		for _, dir := range candidateDirs {
			summary, err := loadKCLModuleSummary(ctx, realRepoRoot, dir, cache, logger)
			if err != nil {
				return nil, false, err
			}
			if !summary.loaded || !KCLArtifactMatchesPackage(artifactName, summary.packageName) {
				continue
			}
			if len(summary.resourceNames) > 0 {
				collected = append(collected, summary.resourceNames...)
				if HasKCLVersionDrift(artifactTag, summary.version) {
					versionDrift = true
				}
			}
			break
		}
	}
	if len(collected) == 0 {
		return nil, false, nil
	}
	return mergeSortedUniqueNames(nil, collected), versionDrift, nil
}

func loadKCLModuleSummary(
	ctx context.Context,
	realRepoRoot string,
	kclDir string,
	cache map[string]kclModuleSummary,
	logger *slog.Logger,
) (kclModuleSummary, error) {
	if err := ctx.Err(); err != nil {
		return kclModuleSummary{}, err
	}
	if cached, ok := cache[kclDir]; ok {
		return cached, nil
	}

	resolvedDir, ok := resolvePathInsideRoot(realRepoRoot, kclDir)
	if !ok {
		cache[kclDir] = kclModuleSummary{}
		return kclModuleSummary{}, nil
	}
	dirInfo, err := os.Stat(resolvedDir)
	if err != nil || !dirInfo.IsDir() {
		cache[kclDir] = kclModuleSummary{}
		return kclModuleSummary{}, nil
	}

	modPath, ok := resolvePathInsideRoot(realRepoRoot, filepath.Join(resolvedDir, "kcl.mod"))
	if !ok {
		cache[kclDir] = kclModuleSummary{}
		return kclModuleSummary{}, nil
	}
	modBody, ok := readBoundedFile(modPath, maxKCLModBytes)
	if !ok {
		cache[kclDir] = kclModuleSummary{}
		return kclModuleSummary{}, nil
	}
	pkgName, pkgVersion := ParseKCLModPackage(string(modBody))
	if pkgName == "" {
		cache[kclDir] = kclModuleSummary{}
		return kclModuleSummary{}, nil
	}

	names, err := scanKCLDirResourceNames(ctx, realRepoRoot, resolvedDir, logger)
	if err != nil {
		return kclModuleSummary{}, err
	}
	summary := kclModuleSummary{
		loaded:        true,
		packageName:   pkgName,
		version:       pkgVersion,
		resourceNames: names,
	}
	cache[kclDir] = summary
	return summary, nil
}

func scanKCLDirResourceNames(
	ctx context.Context,
	realRepoRoot string,
	kclDir string,
	logger *slog.Logger,
) ([]string, error) {
	return scanKCLDirResourceNamesWithCaps(
		ctx,
		realRepoRoot,
		kclDir,
		maxKCLScanFiles,
		maxKCLModuleTotalBytes,
		logger,
	)
}

func scanKCLDirResourceNamesWithCaps(
	ctx context.Context,
	realRepoRoot string,
	kclDir string,
	maxFiles int,
	maxTotalBytes int64,
	logger *slog.Logger,
) ([]string, error) {
	var collected []string
	scannedFiles := 0
	var scannedBytes int64
	capHit := false

	walkErr := filepath.WalkDir(kclDir, func(path string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		name := d.Name()
		lowerName := strings.ToLower(name)
		if d.IsDir() {
			if path != kclDir {
				if strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				if _, excluded := excludedKCLDirSegments[lowerName]; excluded {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(lowerName, ".k") || strings.HasSuffix(lowerName, "_test.k") {
			return nil
		}
		if scannedFiles >= maxFiles || scannedBytes >= maxTotalBytes {
			capHit = true
			return fs.SkipAll
		}
		scannedFiles++
		resolvedFile, ok := resolvePathInsideRoot(realRepoRoot, path)
		if !ok {
			return nil
		}
		remaining := maxTotalBytes - scannedBytes
		fileCap := min(shared.SourceReadCap(), remaining)
		if fileCap <= 0 {
			capHit = true
			return fs.SkipAll
		}
		body, readOK := readBoundedFile(resolvedFile, fileCap)
		if !readOK {
			if info, statErr := os.Stat(resolvedFile); statErr == nil && info.Mode().IsRegular() && info.Size() > fileCap {
				capHit = true
			}
			return nil
		}
		scannedBytes += int64(len(body))
		collected = append(collected, esyaml.ExtractCrossplaneKCLResourceNames(string(body))...)
		return nil
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if walkErr != nil {
		return nil, walkErr
	}
	if capHit && logger != nil {
		logger.WarnContext(
			ctx,
			"Crossplane KCL module scan hit budget cap",
			slog.Int("scanned_files", scannedFiles),
			slog.Int64("scanned_bytes", scannedBytes),
			slog.Int("max_files", maxFiles),
			slog.Int64("max_bytes", maxTotalBytes),
		)
	}
	if len(collected) == 0 {
		return nil, nil
	}
	return mergeSortedUniqueNames(nil, collected), nil
}

func resolvePathInsideRoot(realRepoRoot, targetPath string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(filepath.Clean(targetPath))
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(realRepoRoot, resolved)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return resolved, true
}

func readBoundedFile(path string, maxBytes int64) ([]byte, bool) {
	f, err := os.Open(filepath.Clean(path)) // #nosec G304 -- caller verified path resolves inside realRepoRoot
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return nil, false
	}
	return data, true
}

func splitCommaResourceNames(joined string) []string {
	if strings.TrimSpace(joined) == "" {
		return nil
	}
	parts := strings.Split(joined, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func mergeSortedUniqueNames(existing, added []string) []string {
	combined := make([]string, 0, len(existing)+len(added))
	combined = append(combined, existing...)
	combined = append(combined, added...)
	sort.Strings(combined)
	return slices.Compact(combined)
}
