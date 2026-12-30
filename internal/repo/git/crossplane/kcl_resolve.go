// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package crossplane

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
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
	"vendor":       {},
	"node_modules": {},
	"build":        {},
	"dist":         {},
	"target":       {},
}

type kclModuleCacheEntry struct {
	headerLoaded  bool
	valid         bool
	resolvedDir   string
	packageName   string
	version       string
	scanned       bool
	resourceNames []string
}

type stagedCompositionUpdate struct {
	row            map[string]any
	shapeEntity    *shape.Entity
	resourceNames  string
	resourceCount  int
	resourceSource string
	versionDrift   bool
	addedCount     int
}

type kclEnrichOptions struct {
	pathRules       discovery.PathRules
	honorEshuIgnore bool
	eshuIgnored     func(string) bool
	maxFiles        int
	maxTotalBytes   int64
	onBeforeScan    func(kclDir string)
}

func defaultKCLEnrichOptions(pathRules discovery.PathRules, honorEshuIgnore bool) kclEnrichOptions {
	return kclEnrichOptions{
		pathRules:       pathRules,
		honorEshuIgnore: honorEshuIgnore,
		maxFiles:        maxKCLScanFiles,
		maxTotalBytes:   maxKCLModuleTotalBytes,
	}
}

// EnrichKCLCompositions resolves co-located in-repo kcl/ modules for
// Pipeline-mode Crossplane Compositions whose function-kcl steps reference
// external KCL artifacts (for example oci://... or git::...).
//
// Matching is fail-closed: a kcl/ directory is admitted only when its kcl.mod
// resolves strictly inside the repository root, declares a [package] name
// matching the external artifact basename (exact or without a leading "kcl-"
// prefix), and yields at least one static composition-resource-name from
// bounded non-test *.k files (scanned lazily only after the package name
// matches, honoring both pathRules and repo-local .eshuignore when
// honorEshuIgnore is true). Updates are staged and applied in lockstep to both
// parsedFiles (file facts) and shapeFiles (content_entity facts) only after
// resolution completes without error; if ctx is cancelled mid-call, nothing is
// mutated and ctx.Err() is returned.
func EnrichKCLCompositions(
	ctx context.Context,
	repoPath string,
	shapeFiles []shape.File,
	parsedFiles []map[string]any,
	pathRules discovery.PathRules,
	honorEshuIgnore bool,
	logger *slog.Logger,
) error {
	return enrichKCLCompositionsWithOptions(
		ctx,
		repoPath,
		shapeFiles,
		parsedFiles,
		logger,
		defaultKCLEnrichOptions(pathRules, honorEshuIgnore),
	)
}

func enrichKCLCompositionsWithOptions(
	ctx context.Context,
	repoPath string,
	shapeFiles []shape.File,
	parsedFiles []map[string]any,
	logger *slog.Logger,
	opts kclEnrichOptions,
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
	if opts.eshuIgnored == nil {
		opts.eshuIgnored = discovery.NewEshuIgnoreMatcher(realRepoRoot, opts.honorEshuIgnore)
	}
	cache := make(map[string]*kclModuleCacheEntry)
	var staged []stagedCompositionUpdate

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
				opts,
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
			addedCount := max(len(merged)-len(existing), 0)

			var targetEntity *shape.Entity
			rowName, _ := row["name"].(string)
			if rowIdx < len(shapeEntities) && shapeEntities[rowIdx].Name == strings.TrimSpace(rowName) {
				targetEntity = &shapeEntities[rowIdx]
			}
			staged = append(staged, stagedCompositionUpdate{
				row:            row,
				shapeEntity:    targetEntity,
				resourceNames:  strings.Join(merged, ","),
				resourceCount:  len(merged),
				resourceSource: resourceSource,
				versionDrift:   versionDrift,
				addedCount:     addedCount,
			})
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if len(staged) == 0 {
		return nil
	}

	addedResources := 0
	driftComps := 0
	for _, upd := range staged {
		upd.row["resource_names"] = upd.resourceNames
		upd.row["resource_count"] = upd.resourceCount
		upd.row["resource_source"] = upd.resourceSource
		if upd.versionDrift {
			upd.row["kcl_version_drift"] = true
			driftComps++
		}
		addedResources += upd.addedCount

		if upd.shapeEntity != nil {
			if upd.shapeEntity.Metadata == nil {
				upd.shapeEntity.Metadata = make(map[string]any)
			}
			upd.shapeEntity.Metadata["resource_names"] = upd.resourceNames
			upd.shapeEntity.Metadata["resource_count"] = upd.resourceCount
			upd.shapeEntity.Metadata["resource_source"] = upd.resourceSource
			if upd.versionDrift {
				upd.shapeEntity.Metadata["kcl_version_drift"] = true
			}
		}
	}

	if logger != nil {
		logger.InfoContext(
			ctx,
			"resolved co-located Crossplane KCL compositions",
			slog.Int("enriched_composition_count", len(staged)),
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
	cache map[string]*kclModuleCacheEntry,
	logger *slog.Logger,
	opts kclEnrichOptions,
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
			entry, err := loadKCLModuleHeader(ctx, realRepoRoot, dir, cache)
			if err != nil {
				return nil, false, err
			}
			if !entry.valid || !KCLArtifactMatchesPackage(artifactName, entry.packageName) {
				continue
			}
			names, err := ensureKCLModuleScanned(ctx, realRepoRoot, entry, logger, opts)
			if err != nil {
				return nil, false, err
			}
			if len(names) > 0 {
				collected = append(collected, names...)
				if HasKCLVersionDrift(artifactTag, entry.version) {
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

func loadKCLModuleHeader(
	ctx context.Context,
	realRepoRoot string,
	kclDir string,
	cache map[string]*kclModuleCacheEntry,
) (*kclModuleCacheEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if cached, ok := cache[kclDir]; ok && cached.headerLoaded {
		return cached, nil
	}

	entry := &kclModuleCacheEntry{headerLoaded: true}
	resolvedDir, ok := resolvePathInsideRoot(realRepoRoot, kclDir)
	if !ok {
		cache[kclDir] = entry
		return entry, nil
	}
	dirInfo, err := os.Stat(resolvedDir)
	if err != nil || !dirInfo.IsDir() {
		cache[kclDir] = entry
		return entry, nil
	}

	modPath, ok := resolvePathInsideRoot(realRepoRoot, filepath.Join(resolvedDir, "kcl.mod"))
	if !ok {
		cache[kclDir] = entry
		return entry, nil
	}
	modBody, ok := readBoundedFile(modPath, maxKCLModBytes)
	if !ok {
		cache[kclDir] = entry
		return entry, nil
	}
	pkgName, pkgVersion := ParseKCLModPackage(string(modBody))
	if pkgName == "" {
		cache[kclDir] = entry
		return entry, nil
	}

	entry.valid = true
	entry.resolvedDir = resolvedDir
	entry.packageName = pkgName
	entry.version = pkgVersion
	cache[kclDir] = entry
	return entry, nil
}

func ensureKCLModuleScanned(
	ctx context.Context,
	realRepoRoot string,
	entry *kclModuleCacheEntry,
	logger *slog.Logger,
	opts kclEnrichOptions,
) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if entry.scanned {
		return entry.resourceNames, nil
	}
	if opts.onBeforeScan != nil {
		opts.onBeforeScan(entry.resolvedDir)
	}
	names, err := scanKCLDirResourceNamesWithCaps(
		ctx,
		realRepoRoot,
		entry.resolvedDir,
		opts.pathRules,
		opts.eshuIgnored,
		opts.maxFiles,
		opts.maxTotalBytes,
		logger,
	)
	if err != nil {
		return nil, err
	}
	entry.scanned = true
	entry.resourceNames = names
	return names, nil
}
