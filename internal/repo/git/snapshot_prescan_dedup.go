// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/prescancache"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-parser"
)

type prescanCacheSession struct {
	cacheDir            string
	repoRoot            string
	goModDigest         string
	parserVersion       string
	headCommitSHA       string
	cache               *prescancache.RepoCache
	isDelta             bool
	importsCacheHit     bool
	importsScannedFiles int
	goCacheHit          bool
}

func openPreScanCacheSession(
	cacheDir string,
	repoRoot string,
	discoveredPaths []string,
	parserVersion string,
	headCommitSHA string,
	expectedBaselineCommitSHA string,
	isDelta bool,
) prescanCacheSession {
	session := prescanCacheSession{
		cacheDir:      strings.TrimSpace(cacheDir),
		repoRoot:      repoRoot,
		parserVersion: parserVersion,
		headCommitSHA: strings.TrimSpace(headCommitSHA),
		isDelta:       isDelta,
	}
	if session.cacheDir == "" {
		return session
	}
	digest, err := prescancache.ComputeGoModDigest(repoRoot, discoveredPaths)
	if err != nil {
		return session
	}
	session.goModDigest = digest
	if isDelta {
		if loaded, ok := prescancache.LoadForDelta(session.cacheDir, repoRoot, digest, parserVersion, expectedBaselineCommitSHA); ok {
			session.cache = loaded
			return session
		}
	}
	session.cache = prescancache.NewEmpty(repoRoot, digest, parserVersion)
	return session
}

func (s *prescanCacheSession) preScanImports(
	engine *parser.Engine,
	legacyFiles []discovery.FileWithSize,
	workers int,
) (map[string][]string, []parser.PreScanFileStat, []parser.PreScanSkip, error) {
	allPaths := discovery.FilePaths(legacyFiles)
	if s.cache != nil && s.isDelta && len(s.cache.ImportFileStats) > 0 {
		if changed, deleted, freshStats, ok := prescancache.DiffFiles(s.repoRoot, s.cache.ImportFileStats, allPaths); ok {
			var (
				partial map[string][]string
				stats   []parser.PreScanFileStat
				skips   []parser.PreScanSkip
				err     error
			)
			if len(changed) > 0 {
				partial, stats, skips, err = engine.PreScanRepositoryPathsSkippingOversizeStats(s.repoRoot, changed, workers)
				if err != nil {
					return nil, nil, nil, err
				}
			}
			prescancache.UpdateImportNames(s.repoRoot, s.cache.ImportNamesByRelPath, changed, deleted, partial)
			s.cache.ImportFileStats = freshStats
			s.importsCacheHit = true
			s.importsScannedFiles = len(changed)
			return prescancache.BuildImportsMap(s.repoRoot, s.cache.ImportNamesByRelPath), stats, skips, nil
		}
	}
	importsMap, stats, skips, err := engine.PreScanRepositoryPathsSkippingOversizeStats(s.repoRoot, allPaths, workers)
	if err != nil {
		return nil, nil, nil, err
	}
	s.importsScannedFiles = len(allPaths)
	if s.cache != nil {
		if _, _, freshStats, ok := prescancache.DiffFiles(s.repoRoot, nil, allPaths); ok {
			s.cache.ImportFileStats = freshStats
			s.cache.ImportNamesByRelPath = make(map[string][]string, len(allPaths))
			prescancache.UpdateImportNames(s.repoRoot, s.cache.ImportNamesByRelPath, allPaths, nil, importsMap)
		}
	}
	return importsMap, stats, skips, nil
}

func (s *prescanCacheSession) preScanGoSemanticRoots(
	engine *parser.Engine,
	preScanPaths []string,
	workers int,
) (parser.GoPackageSemanticRoots, error) {
	goPaths := make([]string, 0)
	for _, p := range preScanPaths {
		if strings.EqualFold(filepath.Ext(p), ".go") {
			goPaths = append(goPaths, p)
		}
	}
	if s.cache != nil && s.isDelta && len(s.cache.GoFileStats) > 0 {
		if changed, deleted, freshStats, ok := prescancache.DiffFiles(s.repoRoot, s.cache.GoFileStats, goPaths); ok && len(changed) == 0 && len(deleted) == 0 {
			s.cache.GoFileStats = freshStats
			s.goCacheHit = true
			return prescancache.RestoreGoSemanticRoots(s.repoRoot, s.cache.GoSemanticRootsByRel), nil
		}
	}
	roots, err := engine.PreScanGoPackageSemanticRootsWithWorkers(s.repoRoot, preScanPaths, workers)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if _, _, freshStats, ok := prescancache.DiffFiles(s.repoRoot, nil, goPaths); ok {
			s.cache.GoFileStats = freshStats
			s.cache.GoSemanticRootsByRel = prescancache.StoreGoSemanticRoots(s.repoRoot, roots)
		}
	}
	return roots, nil
}

func (s NativeRepositorySnapshotter) runPreScanStages(
	ctx context.Context,
	engine *parser.Engine,
	repoPath string,
	commitSHA string,
	repository SelectedRepository,
	fullFileSet discovery.RepoFileSet,
	parserFileSet *discovery.RepoFileSet,
	preScanFileSet *discovery.RepoFileSet,
	legacyPreScanFiles []discovery.FileWithSize,
	deriveEligiblePreScanFiles []discovery.FileWithSize,
	snapshot *RepositorySnapshot,
	discoveryStats *discovery.DiscoveryStats,
) (prescanCacheSession, map[string][]string, parser.GoPackageSemanticRoots, error) {
	cacheSession := openPreScanCacheSession(
		s.PreScanCacheDir,
		repoPath,
		fullFileSet.FilePaths(),
		GenerationContentVersion(),
		commitSHA,
		repository.DeltaBaselineCommitSHA,
		repository.Delta,
	)

	preScanStartedAt := time.Now()
	importsMap, preScanFileStats, preScanSkips, err := cacheSession.preScanImports(
		engine,
		legacyPreScanFiles,
		effectiveSnapshotParseWorkers(s.ParseWorkers),
	)
	if err != nil {
		return cacheSession, nil, nil, fmt.Errorf("pre-scan repository imports for %q: %w", repoPath, err)
	}
	parserFileSet.Files = s.skipPreScanGrownFiles(ctx, fullFileSet.RepoRoot, preScanSkips, parserFileSet.Files, snapshot, discoveryStats)
	preScanFileSet.Files = withoutPreScanSkips(preScanFileSet.Files, preScanSkips)
	preScanEndedAt := time.Now()
	preScanSummary := preScanLanguageSummary(ctx, s, preScanFileStats)
	s.recordSnapshotStageAt(
		ctx, repoPath, telemetry.SnapshotStagePreScan, preScanStartedAt, preScanEndedAt,
		slog.Int("file_count", len(legacyPreScanFiles)),
		slog.Int("scanned_file_count", cacheSession.importsScannedFiles),
		slog.Bool("prescan_cache_hit", cacheSession.importsCacheHit),
		slog.Int("import_symbol_count", len(importsMap)),
		slog.Int("pre_scan_workers", effectiveSnapshotParseWorkers(s.ParseWorkers)),
		slog.Int("derive_from_parse_file_count", len(deriveEligiblePreScanFiles)),
		slog.Any("language_prescan_summary", preScanSummary),
	)

	goPackageSemanticPreScanStartedAt := time.Now()
	goPackageTargets, err := cacheSession.preScanGoSemanticRoots(
		engine,
		preScanFileSet.FilePaths(),
		effectiveSnapshotParseWorkers(s.ParseWorkers),
	)
	if err != nil {
		return cacheSession, nil, nil, fmt.Errorf("pre-scan go package interface params for %q: %w", repoPath, err)
	}
	s.recordSnapshotStage(
		ctx, repoPath, telemetry.SnapshotStageGoPackageSemanticPreScan, goPackageSemanticPreScanStartedAt,
		slog.Int("file_count", len(preScanFileSet.Files)),
		slog.Bool("prescan_cache_hit", cacheSession.goCacheHit),
		slog.Int("go_package_target_count", len(goPackageTargets)),
	)
	return cacheSession, importsMap, goPackageTargets, nil
}

func (s *prescanCacheSession) recordDerivedImportsAndSave(
	ctx context.Context,
	logger *slog.Logger,
	deriveEligibleFiles []discovery.FileWithSize,
	importsMap map[string][]string,
) {
	if s.cache == nil || s.cacheDir == "" {
		return
	}
	if len(deriveEligibleFiles) > 0 {
		derivedPaths := discovery.FilePaths(deriveEligibleFiles)
		if _, _, freshStats, ok := prescancache.DiffFiles(s.repoRoot, nil, derivedPaths); ok {
			for rel, st := range freshStats {
				s.cache.ImportFileStats[rel] = st
			}
			prescancache.UpdateImportNames(s.repoRoot, s.cache.ImportNamesByRelPath, derivedPaths, nil, importsMap)
		}
	}
	s.cache.HeadCommitSHA = s.headCommitSHA
	if err := prescancache.Save(s.cacheDir, s.cache); err != nil && logger != nil {
		logger.DebugContext(ctx, "prescan cache save failed; continuing without cache", slog.String("repo_path", s.repoRoot), slog.Any("error", err))
	}
}

// partitionPreScanFilesForDerive splits files into legacyFiles (still routed
// through Engine.PreScanRepositoryPathsWithWorkers) and deriveEligibleFiles
// (php, javascript, typescript, tsx — parser.IsDerivedPreScanLanguage), so
// the collector can skip a dedicated pre-scan tree-sitter pass for the
// languages proven (#4764) to reproduce their ImportsMap contribution from
// the parse-stage payload alone.
//
// deriveFromParseEnabled MUST be false whenever this generation's parse stage
// does not cover the same file set pre-scan does — i.e. any delta sync with
// FileTargets set, where fullParserFiles (what pre-scan needs) is broader
// than parserFileSet.Files (what parse actually visits this cycle). Passing
// true in that case would silently drop ImportsMap entries for unchanged
// derive-eligible files. See git_snapshot_native.go's SnapshotRepository for
// the caller that decides this.
func partitionPreScanFilesForDerive(
	files []discovery.FileWithSize,
	registry parser.Registry,
	deriveFromParseEnabled bool,
) (legacyFiles []discovery.FileWithSize, deriveEligibleFiles []discovery.FileWithSize) {
	if !deriveFromParseEnabled {
		return files, nil
	}
	legacyFiles = make([]discovery.FileWithSize, 0, len(files))
	deriveEligibleFiles = make([]discovery.FileWithSize, 0, len(files))
	for _, file := range files {
		definition, ok := registry.LookupByPath(file.Path)
		if !ok || !parser.IsDerivedPreScanLanguage(definition.Language) {
			legacyFiles = append(legacyFiles, file)
			continue
		}
		deriveEligibleFiles = append(deriveEligibleFiles, file)
	}
	return legacyFiles, deriveEligibleFiles
}

// mergeParsedFilesIntoDerivedImportsMap folds every derive-eligible parsed
// payload's declaration names into importsMap, reproducing the ImportsMap
// contribution Engine.PreScanRepositoryPathsWithWorkers would have returned
// for those same files, without a second tree-sitter parse pass. Payloads for
// languages outside parser.IsDerivedPreScanLanguage are skipped: their
// ImportsMap contribution already came from the legacy pre-scan pass.
func mergeParsedFilesIntoDerivedImportsMap(importsMap map[string][]string, parsedFiles []map[string]any) {
	for _, parsed := range parsedFiles {
		language, _ := parsed["lang"].(string)
		if !parser.IsDerivedPreScanLanguage(language) {
			continue
		}
		absPath, _ := parsed["path"].(string)
		if absPath == "" {
			continue
		}
		for _, name := range parser.DerivePreScanNames(parsed) {
			importsMap[name] = append(importsMap[name], absPath)
		}
	}
}

// finalizeDerivedPreScanImportsMap sorts each name's path list, matching the
// deterministic ordering Engine.PreScanRepositoryPathsWithWorkers guarantees,
// so callers cannot observe an ordering difference between the legacy and
// derive-from-parse code paths.
func finalizeDerivedPreScanImportsMap(importsMap map[string][]string) {
	for _, paths := range importsMap {
		slices.Sort(paths)
	}
}
