// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	collector "github.com/eshu-hq/eshu-collector-git/internal/advisory"
	"github.com/eshu-hq/eshu-collector-git/internal/procgroup"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	runtimedeclaration "github.com/eshu-hq/eshu-collector-git/internal/repo/runtime/declaration"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-parser"
)

// GitRef captures one source-observed Git reference head for a repository.
type GitRef struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	HeadSHA string `json:"head_sha"`
	Default bool   `json:"is_default,omitempty"`
}

// SelectedRepository describes one repository target to snapshot.
type SelectedRepository struct {
	RepoPath                string   `json:"repo_path"`
	GitTreePath             string   `json:"git_tree_path,omitempty"`
	RemoteURL               string   `json:"remote_url"`
	IsDependency            bool     `json:"is_dependency"`
	DisplayName             string   `json:"display_name"`
	Language                string   `json:"language"`
	FileTargets             []string `json:"file_targets"`
	GitRefs                 []GitRef `json:"git_refs,omitempty"`
	Delta                   bool     `json:"delta,omitempty"`
	DeltaIncremental        bool     `json:"delta_incremental,omitempty"`
	DeletedRelativePaths    []string `json:"deleted_relative_paths,omitempty"`
	DeltaBaselineCommitSHA  string   `json:"delta_baseline_commit_sha,omitempty"`
	DeltaUnionBaseCommitSHA string   `json:"delta_union_base_commit_sha,omitempty"`
	Reconcile               bool     `json:"reconcile,omitempty"`
	ReconcileReason         string   `json:"reconcile_reason,omitempty"`
	DefaultBranchChanged    bool     `json:"default_branch_changed,omitempty"`
	SourceCommitSHA         string   `json:"source_commit_sha,omitempty"`
	PreparseIdentity        string   `json:"preparse_identity,omitempty"`
	Ref                     string   `json:"ref,omitempty"`
}

// PreparseSyncOptions carries the non-snapshotter settings that fold into the
// pre-parse identity config digest.
type PreparseSyncOptions struct {
	DependencyMode     bool
	DependencyName     string
	DependencyLanguage string
	GitlabHost         string
}

// StreamRecorder carries optional telemetry instruments and logger for fact
// stream emission.
type StreamRecorder struct {
	Instruments *telemetry.Instruments
	Logger      *slog.Logger
}

// StreamSummary reports exact post-drain emission statistics.
type StreamSummary struct {
	FactCount        int64
	FreshnessHint    string
	StreamDropped    bool
	DroppedPaths     []string
	SnapshotDegraded bool
	DegradedReason   telemetry.PreparseIdentityDropReason
}

type (
	composerRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	rubyRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	jvmRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	iacRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	rustRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	elixirRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	haskellRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	swiftRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	pythonRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	dotNetRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	dartRuntimeSnapshot struct {
		Extraction runtimedeclaration.Extraction
		Digest     string
	}
	composerRuntimeUnparsed struct {
		Path       string
		ByteSize   int
		Digest     string
		SkipReason string
	}
)

// RepositorySnapshot captures one repository parse snapshot and content transport.
type RepositorySnapshot struct {
	RepoPath                     string                             `json:"repo_path"`
	GitTreePath                  string                             `json:"git_tree_path,omitempty"`
	RemoteURL                    string                             `json:"remote_url"`
	FileCount                    int                                `json:"file_count"`
	HeadCommitSHA                string                             `json:"head_commit_sha,omitempty"`
	ImportsMap                   map[string][]string                `json:"imports_map"`
	FileData                     []map[string]any                   `json:"file_data"`
	ComposerRuntime              map[string]composerRuntimeSnapshot `json:"-"`
	ComposerRuntimeExpected      bool                               `json:"-"`
	ComposerRuntimeUnparsed      []composerRuntimeUnparsed          `json:"-"`
	PythonRuntime                map[string]pythonRuntimeSnapshot   `json:"-"`
	PythonRuntimeExpected        bool                               `json:"-"`
	RubyRuntime                  map[string]rubyRuntimeSnapshot     `json:"-"`
	RubyRuntimeExpected          bool                               `json:"-"`
	JVMRuntime                   map[string]jvmRuntimeSnapshot      `json:"-"`
	JVMRuntimeExpected           bool                               `json:"-"`
	DotNetRuntime                map[string]dotNetRuntimeSnapshot   `json:"-"`
	DotNetRuntimeExpected        bool                               `json:"-"`
	DartRuntime                  map[string]dartRuntimeSnapshot     `json:"-"`
	DartRuntimeExpected          bool                               `json:"-"`
	IACRuntime                   map[string]iacRuntimeSnapshot      `json:"-"`
	IACRuntimeExpected           bool                               `json:"-"`
	RustRuntime                  map[string]rustRuntimeSnapshot     `json:"-"`
	RustRuntimeExpected          bool                               `json:"-"`
	ElixirRuntime                map[string]elixirRuntimeSnapshot   `json:"-"`
	ElixirRuntimeExpected        bool                               `json:"-"`
	HaskellRuntime               map[string]haskellRuntimeSnapshot  `json:"-"`
	HaskellRuntimeExpected       bool                               `json:"-"`
	SwiftRuntime                 map[string]swiftRuntimeSnapshot    `json:"-"`
	SwiftRuntimeExpected         bool                               `json:"-"`
	ContentFiles                 []model.ContentFileSnapshot        `json:"content_files"`
	ContentEntities              []model.ContentEntitySnapshot      `json:"content_entities"`
	GitRefs                      []GitRef                           `json:"git_refs,omitempty"`
	TerraformStateCandidates     []TerraformStateCandidate          `json:"terraform_state_candidates,omitempty"`
	OversizeSkippedFiles         []SkippedOversizeFile              `json:"oversize_skipped_files,omitempty"`
	DiscoveryAdvisory            *collector.DiscoveryAdvisoryReport `json:"discovery_advisory,omitempty"`
	ContentFileMetas             []model.ContentFileMeta            `json:"content_file_metas,omitempty"`
	DocumentationFileMetas       []model.ContentFileMeta            `json:"documentation_file_metas,omitempty"`
	WorkflowImageFileMetas       []model.ContentFileMeta            `json:"workflow_image_file_metas,omitempty"`
	ContentStores                map[string]parser.ContentStore     `json:"content_stores,omitempty"`
	ContentStoreFallbackRegistry parser.Registry                    `json:"-"`
	Delta                        bool                               `json:"delta,omitempty"`
	DeltaIncremental             bool                               `json:"delta_incremental,omitempty"`
	DeltaRelativePaths           []string                           `json:"delta_relative_paths,omitempty"`
	DeletedRelativePaths         []string                           `json:"deleted_relative_paths,omitempty"`
	DeltaBaselineCommitSHA       string                             `json:"delta_baseline_commit_sha,omitempty"`
	DeltaUnionBaseCommitSHA      string                             `json:"delta_union_base_commit_sha,omitempty"`
	Reconcile                    bool                               `json:"reconcile,omitempty"`
	ReconcileReason              string                             `json:"reconcile_reason,omitempty"`
	PreparseIdentity             string                             `json:"preparse_identity,omitempty"`
	DefaultBranchChanged         bool                               `json:"default_branch_changed,omitempty"`
	TaintEvidence                []TaintEvidenceSnapshot            `json:"taint_evidence,omitempty"`
	InterprocTaintEvidence       []InterprocTaintEvidenceSnapshot   `json:"interproc_taint_evidence,omitempty"`
	FunctionSummaries            []FunctionSummarySnapshot          `json:"function_summaries,omitempty"`
	FunctionSources              []FunctionSourceSnapshot           `json:"function_sources,omitempty"`
	DataflowFunctions            []DataflowFunctionSnapshot         `json:"dataflow_functions,omitempty"`
	DataflowCatalogVersions      []DataflowCatalogVersionSnapshot   `json:"dataflow_catalog_versions,omitempty"`
	DataflowScanned              bool                               `json:"dataflow_scanned,omitempty"`
	// SCIPArtifactDigests are sorted SHA-256 digests of discovered
	// prebuilt .scip artifacts folded into the freshness hint.
	SCIPArtifactDigests []string `json:"-"`
}

// DataflowCatalogVersionSnapshot is one parser-emitted value-flow catalog content hash.
type DataflowCatalogVersionSnapshot struct {
	Language string `json:"language"`
	Catalog  string `json:"catalog"`
	Version  string `json:"version"`
}

// TaintEvidenceSnapshot is one intraprocedural value-flow taint finding.
type TaintEvidenceSnapshot struct {
	FunctionUID  string  `json:"function_uid"`
	RelativePath string  `json:"relative_path"`
	FunctionName string  `json:"function_name"`
	Language     string  `json:"language"`
	Kind         string  `json:"kind"`
	SinkKind     string  `json:"sink_kind"`
	SourceKind   string  `json:"source_kind"`
	Binding      string  `json:"binding"`
	SourceLine   int     `json:"source_line"`
	SinkLine     int     `json:"sink_line"`
	Confidence   float64 `json:"confidence"`
	ClassContext string  `json:"class_context,omitempty"`
	SinkLabel    string  `json:"sink_label,omitempty"`
	SourceLabel  string  `json:"source_label,omitempty"`
	GuardReason  string  `json:"guard_reason,omitempty"`
}

// InterprocTaintEvidenceSnapshot is one cross-function value-flow finding.
type InterprocTaintEvidenceSnapshot struct {
	SourceFunctionUID  string           `json:"source_function_uid"`
	SinkFunctionUID    string           `json:"sink_function_uid"`
	RelativePath       string           `json:"relative_path"`
	SourceFunctionName string           `json:"source_function_name"`
	SinkFunctionName   string           `json:"sink_function_name"`
	Language           string           `json:"language"`
	SinkKind           string           `json:"sink_kind"`
	SourceKind         string           `json:"source_kind"`
	Confidence         float64          `json:"confidence"`
	Cloud              bool             `json:"cloud,omitempty"`
	WhyTrail           []map[string]any `json:"why_trail,omitempty"`
	WhyTrailTruncated  bool             `json:"why_trail_truncated,omitempty"`
}

func newGitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return procgroup.NewProcessGroupCommand(ctx, "git", args...)
}

func canonicalLocalPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		trimmed = abs
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		return resolved
	}
	return filepath.Clean(trimmed)
}

func sortUniquePathStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

// RepositoryDefaultBranch returns the default branch name from refs, if any.
func RepositoryDefaultBranch(refs []GitRef) string {
	return repositoryDefaultBranch(refs)
}

func repositoryDefaultBranch(refs []GitRef) string {
	for _, ref := range refs {
		if ref.Default {
			return strings.TrimSpace(ref.Name)
		}
	}
	return ""
}

func repositoryFactGitRefsPayload(refs []GitRef) []map[string]any {
	if len(refs) == 0 {
		return nil
	}
	payload := make([]map[string]any, 0, len(refs))
	for _, ref := range refs {
		name := strings.TrimSpace(ref.Name)
		headSHA := strings.TrimSpace(ref.HeadSHA)
		if name == "" || headSHA == "" {
			continue
		}
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = "branch"
		}
		payload = append(payload, map[string]any{
			"name":       name,
			"kind":       kind,
			"head_sha":   headSHA,
			"is_default": ref.Default,
		})
	}
	return payload
}

// SnapshotFreshnessHint computes the deterministic content freshness hint for snapshot.
func SnapshotFreshnessHint(snapshot RepositorySnapshot) string {
	return snapshotFreshnessHint(snapshot)
}
