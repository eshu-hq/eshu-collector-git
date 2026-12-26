// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-parser"
)

// commitSHAByRelativePath indexes a snapshot's per-file commit SHAs by relative
// path. It reads RepositorySnapshot, so it belongs with the snapshot types rather
// than in the observability emitter it used to share a file with -- keeping it
// there would have forced observability to import git and closed an import cycle.

func commitSHAByRelativePath(repoPath string, snapshot *RepositorySnapshot) map[string]string {
	result := make(map[string]string, len(snapshot.ContentFileMetas)+len(snapshot.ContentFiles))
	for _, meta := range snapshot.ContentFileMetas {
		if strings.TrimSpace(meta.CommitSHA) != "" {
			result[meta.RelativePath] = meta.CommitSHA
		}
	}
	for _, file := range snapshot.ContentFiles {
		if strings.TrimSpace(file.CommitSHA) != "" {
			result[file.RelativePath] = file.CommitSHA
		}
	}
	for _, fileData := range snapshot.FileData {
		if revision := model.PayloadString(fileData, "commit_sha", "source_revision"); revision != "" {
			relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(fileData, "path"))
			result[relativePath] = revision
		}
	}
	return result
}

// buildDataflowCatalogVersions reads parser-emitted dataflow catalog versions
// from parsed file payloads. The versions are freshness-only metadata: they do
// not stream as facts, but they make catalog-only taint changes re-run the
// value-flow path for unchanged source files.
func buildDataflowCatalogVersions(parsedFiles []map[string]any) []DataflowCatalogVersionSnapshot {
	seen := map[DataflowCatalogVersionSnapshot]bool{}
	for _, parsedFile := range parsedFiles {
		rows, _ := parsedFile["dataflow_catalog_versions"].([]map[string]any)
		for _, row := range rows {
			version := DataflowCatalogVersionSnapshot{
				Language: snapshotPayloadString(row, "lang", "language"),
				Catalog:  snapshotPayloadString(row, "catalog"),
				Version:  snapshotPayloadString(row, "version"),
			}
			if version.Language == "" || version.Catalog == "" || version.Version == "" {
				continue
			}
			seen[version] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	versions := make([]DataflowCatalogVersionSnapshot, 0, len(seen))
	for version := range seen {
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool {
		if versions[i].Language != versions[j].Language {
			return versions[i].Language < versions[j].Language
		}
		if versions[i].Catalog != versions[j].Catalog {
			return versions[i].Catalog < versions[j].Catalog
		}
		return versions[i].Version < versions[j].Version
	})
	return versions
}

func relativePathsForSnapshotTargets(repoPath string, fileTargets []string) []string {
	relativePaths := make([]string, 0, len(fileTargets))
	for _, fileTarget := range fileTargets {
		absoluteTarget, err := filepath.Abs(fileTarget)
		if err != nil {
			continue
		}
		if resolvedTarget, resolveErr := filepath.EvalSymlinks(absoluteTarget); resolveErr == nil {
			absoluteTarget = resolvedTarget
		}
		relativePath, err := filepath.Rel(repoPath, absoluteTarget)
		if err != nil {
			continue
		}
		relativePaths = append(relativePaths, filepath.ToSlash(filepath.Clean(relativePath)))
	}
	return normalizeSnapshotRelativePaths(relativePaths)
}

func normalizeSnapshotRelativePaths(relativePaths []string) []string {
	normalized := make([]string, 0, len(relativePaths))
	for _, relativePath := range relativePaths {
		relativePath = filepath.ToSlash(filepath.Clean(relativePath))
		if relativePath == "." || relativePath == "" || relativePath == ".." ||
			strings.HasPrefix(relativePath, "../") || strings.HasPrefix(relativePath, "/") {
			continue
		}
		normalized = append(normalized, relativePath)
	}
	return sortUniquePathStrings(normalized)
}

// snapshotDeclaresEmptyScope reports whether a repository snapshot is
// genuinely fileless, so streamFacts can declare `empty_scope` on the
// generation's repository fact (issue #8657, marker contract #8668).
//
// The gate is strict: it declares only when discovery found zero files
// (FileCount), no file content was parsed or carried on any carrier
// (FileData, ContentFiles, ContentEntities, ContentFileMetas,
// DocumentationFileMetas, WorkflowImageFileMetas), no paths were deleted
// or delta-scoped, and the snapshot is not a delta. A scope whose files
// were discovered but dropped before emission must never declare:
// downstream the build carries zero file facts either way, and only the
// absent declaration keeps the writer-side retract check loud for that
// shape. Documentation-only and other non-file content does not declare:
// those scopes carry no File facts but did observe files, so the probe
// at the writer (not the declaration) decides them against prior nodes.
func snapshotDeclaresEmptyScope(snapshot *RepositorySnapshot) bool {
	if snapshot == nil {
		return false
	}
	if snapshot.Delta {
		return false
	}
	if snapshot.FileCount != 0 {
		return false
	}
	if len(snapshot.FileData) != 0 {
		return false
	}
	if len(snapshot.ContentFiles) != 0 {
		return false
	}
	if len(snapshot.ContentEntities) != 0 {
		return false
	}
	if len(snapshot.ContentFileMetas) != 0 {
		return false
	}
	if len(snapshot.DocumentationFileMetas) != 0 {
		return false
	}
	if len(snapshot.WorkflowImageFileMetas) != 0 {
		return false
	}
	if len(snapshot.DeltaRelativePaths) != 0 {
		return false
	}
	if len(snapshot.DeletedRelativePaths) != 0 {
		return false
	}
	return true
}

type parseLanguageSummary struct {
	Language             string  `json:"language"`
	FileCount            int     `json:"file_count"`
	TotalDurationSeconds float64 `json:"total_duration_seconds"`
	AvgDurationSeconds   float64 `json:"avg_duration_seconds"`
}

type parseLanguageStats struct {
	byLanguage map[string]*parseLanguageSummary
}

func newParseLanguageStats() *parseLanguageStats {
	return &parseLanguageStats{byLanguage: map[string]*parseLanguageSummary{}}
}

func (s *parseLanguageStats) record(language string, durationSeconds float64) {
	if language == "" {
		language = "unknown"
	}
	summary := s.byLanguage[language]
	if summary == nil {
		summary = &parseLanguageSummary{Language: language}
		s.byLanguage[language] = summary
	}
	summary.FileCount++
	summary.TotalDurationSeconds += durationSeconds
	summary.AvgDurationSeconds = summary.TotalDurationSeconds / float64(summary.FileCount)
}

func (s *parseLanguageStats) summaries() []parseLanguageSummary {
	if s == nil || len(s.byLanguage) == 0 {
		return nil
	}
	summaries := make([]parseLanguageSummary, 0, len(s.byLanguage))
	for _, summary := range s.byLanguage {
		summaries = append(summaries, *summary)
	}
	sort.Slice(summaries, func(i, j int) bool {
		if summaries[i].TotalDurationSeconds == summaries[j].TotalDurationSeconds {
			return summaries[i].Language < summaries[j].Language
		}
		return summaries[i].TotalDurationSeconds > summaries[j].TotalDurationSeconds
	})
	return summaries
}

func snapshotParserOptions(
	filePath string,
	goPackageTargets parser.GoPackageSemanticRoots,
	emitDataflow bool,
	repositoryID string,
) parser.Options {
	goOptions := goPackageTargets[filepath.Dir(filePath)]
	return parser.Options{
		IndexSource:                     true,
		VariableScope:                   snapshotParserVariableScope(filePath),
		GoImportedInterfaceParamMethods: goOptions.ImportedInterfaceParamMethods,
		GoDirectMethodCallRoots:         goOptions.DirectMethodCallRoots,
		GoPackageImportPath:             goOptions.ImportPath,
		RepositoryID:                    repositoryID,
		EmitDataflow:                    emitDataflow,
	}
}

func snapshotParserVariableScope(filePath string) string {
	switch filepath.Ext(filePath) {
	case ".java":
		return "module"
	default:
		return "all"
	}
}

// LoadEmitDataflowGate reports whether the value-flow emission gate is enabled,
// reading the ESHU_EMIT_DATAFLOW environment contract. It is off by default so
// the snapshot payload stays byte-identical to before the value-flow feature;
// only an explicit affirmative value enables it.
func LoadEmitDataflowGate(getenv func(string) string) bool {
	return emitDataflowFromEnv(getenv("ESHU_EMIT_DATAFLOW"))
}

// emitDataflowFromEnv parses the affirmative-only ESHU_EMIT_DATAFLOW contract.
func emitDataflowFromEnv(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
