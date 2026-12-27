// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/preparse"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workspace"
)

// RequestConfig is the typed decoding of collector.Request.Config for one
// Git satellite collection claim. Credentials are decoded strictly from stdin
// Request.Config and never logged or echoed.
type RequestConfig struct {
	RepoPath                string
	GitTreePath             string
	RemoteURL               string
	ReposDir                string
	FilesystemRoot          string
	ManagedCopyDir          string
	CloneDepth              int
	Ref                     string
	DisplayName             string
	Language                string
	IsDependency            bool
	DependencyName          string
	DependencyLanguage      string
	GitlabHost              string
	FileTargets             []string
	DeletedRelativePaths    []string
	DeltaBaselineCommitSHA  string
	DeltaUnionBaseCommitSHA string
	DeltaIncremental        bool
	Reconcile               bool
	ReconcileReason         string
	DefaultBranchChanged    bool
	SourceCommitSHA         string
	MaxSkips                int
	StampWithoutParse       bool
	StampProven             bool
	ActiveGeneration        preparse.ActiveGeneration
	EmitDataflow            bool
	ParseWorkers            int
	SCIPEnabled             bool
	SCIPLanguages           []string
	SCIPArtifactPaths       []string
	GoTypesEnabled          *bool
	IgnoredPathGlobs        []discovery.PathGlobRule
	PreservedPathGlobs      []string
	Credentials             workspace.Credentials
}

// DecodeRequestConfig parses raw collector.Request.Config into a validated
// RequestConfig. It rejects missing source selectors and preserves json.Number
// integer fidelity.
func DecodeRequestConfig(raw map[string]any) (RequestConfig, error) {
	if len(raw) == 0 {
		return RequestConfig{}, errors.New("satellite config: config is required")
	}
	cfg := RequestConfig{
		RepoPath:                stringField(raw, "repo_path"),
		GitTreePath:             stringField(raw, "git_tree_path"),
		RemoteURL:               stringField(raw, "remote_url"),
		ReposDir:                stringField(raw, "repos_dir"),
		FilesystemRoot:          stringField(raw, "filesystem_root"),
		ManagedCopyDir:          stringField(raw, "managed_copy_dir"),
		CloneDepth:              intField(raw, "clone_depth"),
		Ref:                     stringField(raw, "ref"),
		DisplayName:             stringField(raw, "display_name"),
		Language:                stringField(raw, "language"),
		IsDependency:            boolField(raw, "is_dependency"),
		DependencyName:          stringField(raw, "dependency_name"),
		DependencyLanguage:      stringField(raw, "dependency_language"),
		GitlabHost:              stringField(raw, "gitlab_host"),
		FileTargets:             stringSliceField(raw, "file_targets"),
		DeletedRelativePaths:    stringSliceField(raw, "deleted_relative_paths"),
		DeltaBaselineCommitSHA:  stringField(raw, "delta_baseline_commit_sha"),
		DeltaUnionBaseCommitSHA: stringField(raw, "delta_union_base_commit_sha"),
		DeltaIncremental:        boolField(raw, "delta_incremental"),
		Reconcile:               boolField(raw, "reconcile"),
		ReconcileReason:         stringField(raw, "reconcile_reason"),
		DefaultBranchChanged:    boolField(raw, "default_branch_changed"),
		SourceCommitSHA:         stringField(raw, "source_commit_sha"),
		MaxSkips:                intField(raw, "max_skips"),
		StampWithoutParse:       boolField(raw, "stamp_without_parse"),
		StampProven:             boolField(raw, "stamp_proven"),
		EmitDataflow:            boolField(raw, "emit_dataflow"),
		ParseWorkers:            intField(raw, "parse_workers"),
		SCIPEnabled:             boolField(raw, "scip_enabled"),
		SCIPLanguages:           stringSliceField(raw, "scip_languages"),
		SCIPArtifactPaths:       stringSliceField(raw, "scip_artifact_paths"),
		GoTypesEnabled:          optionalBoolField(raw, "go_types_enabled"),
		PreservedPathGlobs:      stringSliceField(raw, "preserved_path_globs"),
	}

	if len(cfg.SCIPArtifactPaths) == 0 {
		cfg.SCIPArtifactPaths = csvEnvPaths(os.Getenv("ESHU_SCIP_ARTIFACT_PATHS"))
	}
	if cfg.GoTypesEnabled == nil {
		cfg.GoTypesEnabled = optionalBoolEnv(os.Getenv("ESHU_GO_TYPES_ENABLED"))
	}

	if active, ok := raw["active_generation"].(map[string]any); ok {
		cfg.ActiveGeneration = preparse.ActiveGeneration{
			Present:      boolField(active, "present") || stringField(active, "generation_id") != "",
			GenerationID: stringField(active, "generation_id"),
			CommitSHA:    stringField(active, "commit_sha"),
			Identity:     stringField(active, "identity"),
			IsDelta:      boolField(active, "is_delta"),
			Skips:        intField(active, "skips"),
		}
	}

	for _, entry := range stringSliceField(raw, "ignored_path_globs") {
		pattern, reason, ok := strings.Cut(entry, "=")
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			continue
		}
		if !ok || strings.TrimSpace(reason) == "" {
			reason = "user_glob"
		}
		cfg.IgnoredPathGlobs = append(cfg.IgnoredPathGlobs, discovery.PathGlobRule{
			Pattern: pattern,
			Reason:  strings.TrimSpace(reason),
		})
	}

	// Credentials are accepted strictly from stdin Request.Config (top-level or
	// nested under "credentials"), never from argv or process environment.
	cfg.Credentials = decodeCredentials(raw)

	if cfg.RepoPath == "" && cfg.RemoteURL == "" && cfg.FilesystemRoot == "" {
		return RequestConfig{}, errors.New("satellite config: one of repo_path, remote_url, or filesystem_root is required")
	}
	if cfg.RemoteURL != "" {
		if err := workspace.ValidateRemoteURL(cfg.RemoteURL, cfg.Credentials); err != nil {
			return RequestConfig{}, fmt.Errorf("satellite config: %w", err)
		}
	}
	return cfg, nil
}

func decodeCredentials(raw map[string]any) workspace.Credentials {
	src := raw
	if nested, ok := raw["credentials"].(map[string]any); ok {
		src = nested
	}
	return workspace.Credentials{
		Username:      firstNonEmpty(stringField(src, "username"), stringField(raw, "username")),
		Token:         firstNonEmpty(stringField(src, "token"), stringField(raw, "token")),
		SSHPrivateKey: firstNonEmpty(stringField(src, "ssh_private_key"), stringField(raw, "ssh_private_key")),
		SSHKnownHosts: firstNonEmpty(stringField(src, "ssh_known_hosts"), stringField(raw, "ssh_known_hosts")),
	}
}

func stringField(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func boolField(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

func intField(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return int(i)
		}
	}
	return 0
}

func stringSliceField(m map[string]any, key string) []string {
	switch v := m[key].(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// GoTypesEnabledOrDefault resolves the tri-state go_types_enabled flag:
// absent (nil) means enabled.
func (c RequestConfig) GoTypesEnabledOrDefault() bool {
	return c.GoTypesEnabled == nil || *c.GoTypesEnabled
}

// optionalBoolField decodes a tri-state boolean: absent or non-bool reads
// as nil so callers can apply their own default.
func optionalBoolField(m map[string]any, key string) *bool {
	value, ok := m[key].(bool)
	if !ok {
		return nil
	}
	return &value
}

func optionalBoolEnv(raw string) *bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		value := true
		return &value
	case "0", "false", "no", "off":
		value := false
		return &value
	default:
		return nil
	}
}

func csvEnvPaths(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// ValidateSafeError returns a bounded failure message guaranteed never to leak
// credentials.
func ValidateSafeError(op string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("satellite %s failed", op)
}
