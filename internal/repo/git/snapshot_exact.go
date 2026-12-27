// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/gotypes"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/scipprebuilt"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
)

// runExactResolutionPasses runs prebuilt .scip ingestion followed by the
// pure-Go go/types pass over the parsed files, in place, and rebuilds the
// shape files' entity buckets so materialization carries every exact
// stamp into content_entity.entity_metadata. It returns the sorted
// discovered .scip artifact digests for freshness folding. The prebuilt
// pass runs first so its scope wins edge deduplication; the go/types pass
// then clears only go_types_incomplete on SCIP-covered files.
func (s NativeRepositorySnapshotter) runExactResolutionPasses(
	ctx context.Context,
	repoPath string,
	shapeFiles []shape.File,
	parsedFiles []map[string]any,
	fullParserFiles []discovery.FileWithSize,
) []string {
	if len(parsedFiles) == 0 {
		return nil
	}
	lineCounts := make(map[string]int, len(shapeFiles))
	for _, shapeFile := range shapeFiles {
		lineCounts[shapeFile.Path] = exactutil.LineCount(shapeFile.Body)
	}

	// Full discovered file list lets delta syncs validate definitions in
	// unchanged files (line bounds read from disk inside the pass) so
	// cross-file edges and SCIP coverage match a full sync.
	repoFiles := make([]string, 0, len(fullParserFiles))
	for _, file := range fullParserFiles {
		if rel, err := filepath.Rel(repoPath, file.Path); err == nil {
			repoFiles = append(repoFiles, filepath.ToSlash(filepath.Clean(rel)))
		}
	}
	scipStartedAt := time.Now()
	artifacts, discoverSkips := scipprebuilt.Discover(repoPath, s.SCIPArtifactPaths)
	scipResult := scipprebuilt.IngestWithRepoFiles(repoPath, artifacts, parsedFiles, lineCounts, repoFiles)
	s.recordSCIPPrebuiltTelemetry(ctx, discoverSkips, scipResult)
	if len(artifacts) > 0 || len(discoverSkips) > 0 {
		s.recordSnapshotStage(
			ctx, repoPath, telemetry.SnapshotStagePrebuiltSCIP, scipStartedAt,
			slog.Int("artifact_count", len(artifacts)),
			slog.Int("covered_file_count", len(scipResult.CoveredFiles)),
			slog.Int("skipped_count", len(discoverSkips)+len(scipResult.Skips)),
		)
	}

	if gotypes.EnabledFlag(s.GoTypesEnabled) {
		goStartedAt := time.Now()
		goFiles := make([]string, 0, len(fullParserFiles))
		for _, file := range fullParserFiles {
			if strings.HasSuffix(strings.ToLower(file.Path), ".go") {
				goFiles = append(goFiles, file.Path)
			}
		}
		gtResult := gotypes.Run(gotypes.Input{
			RepoPath:    repoPath,
			ParsedFiles: parsedFiles,
			GoFiles:     goFiles,
			SCIPCovered: scipResult.CoveredFiles,
		})
		if gtResult.Ran {
			s.recordSnapshotStage(
				ctx, repoPath, telemetry.SnapshotStageGoTypes, goStartedAt,
				slog.Int("covered_file_count", len(gtResult.CoveredFiles)),
				slog.Int("incomplete_package_count", gtResult.IncompletePkgs),
				slog.Int("scope_blocker_count", len(gtResult.ScopeBlockers)),
			)
		}
	}

	// shapeFiles and parsedFiles are parallel slices built from the same
	// parse results; rebuild buckets so stamps reach materialization.
	for i := range shapeFiles {
		if i < len(parsedFiles) {
			shapeFiles[i].EntityBuckets = entityBucketsFromParsed(parsedFiles[i])
		}
	}

	digests := append([]string(nil), scipResult.Digests...)
	sort.Strings(digests)
	if len(digests) == 0 {
		return nil
	}
	return digests
}

func (s NativeRepositorySnapshotter) recordSCIPPrebuiltTelemetry(
	ctx context.Context,
	discoverSkips []scipprebuilt.Skip,
	result scipprebuilt.Result,
) {
	allSkips := append(append([]scipprebuilt.Skip(nil), discoverSkips...), result.Skips...)
	for _, skip := range allSkips {
		if s.Logger != nil {
			s.Logger.WarnContext(ctx, "prebuilt scip artifact skipped",
				slog.String("artifact", skip.Path),
				slog.String("reason", skip.Reason),
			)
		}
	}
	if s.Instruments == nil {
		return
	}
	if s.Instruments.SCIPArtifactsSkipped != nil {
		for _, skip := range allSkips {
			s.Instruments.SCIPArtifactsSkipped.Add(ctx, 1, metric.WithAttributes(
				telemetry.AttrReason(skip.Reason),
			))
		}
	}
	if s.Instruments.SCIPArtifactsIngested != nil {
		sources := make([]string, 0, len(result.IngestedBySource))
		for source := range result.IngestedBySource {
			sources = append(sources, source)
		}
		sort.Strings(sources)
		for _, source := range sources {
			s.Instruments.SCIPArtifactsIngested.Add(ctx, int64(result.IngestedBySource[source]),
				metric.WithAttributes(telemetry.AttrSource(source)))
		}
	}
	if s.Instruments.SCIPEdgesEmitted != nil {
		kinds := make([]string, 0, len(result.EdgesByKind))
		for kind := range result.EdgesByKind {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			s.Instruments.SCIPEdgesEmitted.Add(ctx, int64(result.EdgesByKind[kind]),
				metric.WithAttributes(telemetry.AttrEdgeKind(kind)))
		}
	}
}
