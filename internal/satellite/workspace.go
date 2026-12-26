// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/advisory"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workspace"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

type preparedWorkspace struct {
	repoPath        string
	gitTreePath     string
	sourceCommitSHA string
	gitRefs         []git.GitRef
}

func (h Handler) prepareWorkspace(ctx context.Context, cfg RequestConfig) (preparedWorkspace, func(), error) {
	// Mode 1: Managed filesystem copy.
	if cfg.FilesystemRoot != "" {
		sourceRoot, err := workspace.CanonicalPath(cfg.FilesystemRoot)
		if err != nil {
			return preparedWorkspace{}, nil, err
		}
		var targetDir string
		var cleanup func()
		if cfg.ManagedCopyDir == "" {
			tmpDir, err := os.MkdirTemp("", "eshu-git-copy-*")
			if err != nil {
				return preparedWorkspace{}, nil, err
			}
			targetDir = filepath.Join(tmpDir, workspace.SafeBaseName(filepath.Base(sourceRoot), "repo"))
			cleanup = func() { _ = os.RemoveAll(tmpDir) }
		} else {
			if err := workspace.ValidateDistinctTargetDir(sourceRoot, cfg.ManagedCopyDir); err != nil {
				return preparedWorkspace{}, nil, err
			}
			canonManaged, err := workspace.CanonicalPath(cfg.ManagedCopyDir)
			if err != nil {
				return preparedWorkspace{}, nil, err
			}
			slug := workspace.SafePathSlug(filepath.Base(sourceRoot), sourceRoot, "repo")
			if err := workspace.ValidateSafeSingleSegment(slug); err != nil {
				return preparedWorkspace{}, nil, err
			}
			leaf := workspace.SafeBaseName(filepath.Base(sourceRoot), "repo")
			if err := workspace.ValidateSafeSingleSegment(leaf); err != nil {
				return preparedWorkspace{}, nil, err
			}
			targetDir = filepath.Join(canonManaged, ".eshu-managed-copies", slug, leaf)
		}
		copied, err := workspace.CopyManagedRepository(ctx, sourceRoot, targetDir)
		if err != nil {
			if cleanup != nil {
				cleanup()
			}
			return preparedWorkspace{}, nil, err
		}
		commitSHA := firstNonEmpty(cfg.SourceCommitSHA, copied.SourceCommitSHA)
		return preparedWorkspace{
			repoPath:        copied.TargetPath,
			gitTreePath:     sourceRoot,
			sourceCommitSHA: commitSHA,
		}, cleanup, nil
	}

	// Mode 2: Already-prepared local repo_path.
	if cfg.RepoPath != "" {
		absPath, err := filepath.Abs(cfg.RepoPath)
		if err != nil {
			return preparedWorkspace{}, nil, err
		}
		gitTreePath := cfg.GitTreePath
		if gitTreePath == "" {
			gitTreePath = absPath
		}
		commitSHA := cfg.SourceCommitSHA
		if commitSHA == "" && workspace.HasGitMarker(gitTreePath) {
			if head, headErr := workspace.HeadCommitSHA(ctx, gitTreePath); headErr == nil {
				commitSHA = head
			}
		}
		return preparedWorkspace{
			repoPath:        absPath,
			gitTreePath:     gitTreePath,
			sourceCommitSHA: commitSHA,
		}, nil, nil
	}

	// Mode 3: Clone (or fetch existing checkout under repos_dir) from remote_url.
	var targetDir string
	var cleanup func()
	if cfg.ReposDir == "" {
		tmpDir, err := os.MkdirTemp("", "eshu-git-clone-*")
		if err != nil {
			return preparedWorkspace{}, nil, err
		}
		targetDir = filepath.Join(tmpDir, "repo")
		cleanup = func() { _ = os.RemoveAll(tmpDir) }
	} else {
		canonReposDir, err := workspace.CanonicalPath(cfg.ReposDir)
		if err != nil {
			return preparedWorkspace{}, nil, err
		}
		if canonReposDir == filepath.Dir(canonReposDir) {
			return preparedWorkspace{}, nil, fmt.Errorf("%w: repos_dir must not be filesystem root", workspace.ErrUnsafeTargetDir)
		}
		checkoutSlug := repoCheckoutSlug(cfg)
		if err := workspace.ValidateSafeSingleSegment(checkoutSlug); err != nil {
			return preparedWorkspace{}, nil, err
		}
		targetDir = filepath.Join(canonReposDir, checkoutSlug)
	}
	opts := workspace.GitOptions{CloneDepth: cfg.CloneDepth}
	if workspace.HasGitMarker(targetDir) {
		if _, err := workspace.FetchAndCheckout(ctx, targetDir, cfg.Ref, opts, cfg.Credentials); err != nil {
			if cleanup != nil {
				cleanup()
			}
			return preparedWorkspace{}, nil, err
		}
	} else {
		if err := workspace.Clone(ctx, cfg.RemoteURL, targetDir, cfg.Ref, opts, cfg.Credentials); err != nil {
			if cleanup != nil {
				cleanup()
			}
			return preparedWorkspace{}, nil, err
		}
	}
	commitSHA := cfg.SourceCommitSHA
	if commitSHA == "" {
		if head, headErr := workspace.HeadCommitSHA(ctx, targetDir); headErr == nil {
			commitSHA = head
		}
	}
	var refs []git.GitRef
	if remoteRefs, refErr := workspace.RemoteGitRefs(ctx, targetDir, cfg.Credentials); refErr == nil {
		refs = remoteRefs
	}
	return preparedWorkspace{
		repoPath:        targetDir,
		gitTreePath:     targetDir,
		sourceCommitSHA: commitSHA,
		gitRefs:         refs,
	}, cleanup, nil
}

func repoCheckoutSlug(cfg RequestConfig) string {
	normalized := repositoryidentity.NormalizeRemoteURL(cfg.RemoteURL)
	if normalized == "" {
		normalized = strings.TrimSpace(cfg.RemoteURL)
	}
	preferred := cfg.DisplayName
	if preferred == "" {
		if slug := repositoryidentity.RepoSlugFromRemoteURL(normalized); slug != "" {
			preferred = filepath.Base(slug)
		} else {
			preferred = strings.TrimSuffix(filepath.Base(normalized), ".git")
		}
	}
	return workspace.SafePathSlug(preferred, normalized, "repo")
}

func (h Handler) terminalFailure(
	req collector.Request,
	emitter *stream.Emitter,
	failureClass string,
	retryable bool,
	startedAt time.Time,
) (stream.Terminal, error) {
	state := collector.ResultTerminal
	status := collector.Status{
		Class:           collector.StatusFailure,
		FailureClass:    failureClass,
		SourceLatencyMS: latencyMS(startedAt, h.now()),
	}
	if retryable {
		state = collector.ResultRetryable
		status.RetryAfterSeconds = 30
	}
	if err := emitter.EmitStatus(status); err != nil {
		return stream.Terminal{}, err
	}
	return stream.Terminal{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		State:           state,
		Claim:           req.Claim,
		Generation: collector.Generation{
			ID:         req.Claim.GenerationID,
			ObservedAt: startedAt.UTC(),
		},
		Metadata: map[string]any{
			"content_policy_digest": ContentPolicyDigest(),
			"parser_version":        ParserVersion(),
			"failure_class":         failureClass,
		},
	}, nil
}

func buildTerminalMetadata(
	sourceCommitSHA string,
	preparseIdentity string,
	preparseDecision string,
	configDigest string,
	isDelta bool,
	deltaFallbackReason string,
	freshnessHint string,
	adv *advisory.DiscoveryAdvisoryReport,
	streamDropped bool,
	droppedPaths []string,
) map[string]any {
	meta := map[string]any{
		"source_commit_sha":      sourceCommitSHA,
		"preparse_identity":      preparseIdentity,
		"preparse_decision":      preparseDecision,
		"preparse_config_digest": configDigest,
		"delta":                  isDelta,
		"delta_fallback_reason":  deltaFallbackReason,
		"content_policy_digest":  ContentPolicyDigest(),
		"parser_version":         ParserVersion(),
	}
	if freshnessHint != "" {
		meta["freshness_hint"] = freshnessHint
	}
	if adv != nil {
		meta["discovery_advisory"] = adv
	}
	if streamDropped {
		meta["stream_dropped"] = true
		if len(droppedPaths) > 0 {
			meta["stream_dropped_paths"] = droppedPaths
		}
	}
	return meta
}

func sanitizeAdvisory(adv *advisory.DiscoveryAdvisoryReport, repo repositoryidentity.Metadata) *advisory.DiscoveryAdvisoryReport {
	if adv == nil {
		return nil
	}
	cloned := *adv
	cloned.Run.RepoID = repo.ID
	if cloned.Run.RepoPath != "" {
		cloned.Run.RepoPath = filepath.Base(cloned.Run.RepoPath)
	}
	return &cloned
}

func remapTargets(fromRoot, toRoot string, targets []string) []string {
	if fromRoot == toRoot || len(targets) == 0 {
		return targets
	}
	out := make([]string, 0, len(targets))
	for _, target := range targets {
		rel, err := filepath.Rel(fromRoot, target)
		if err != nil || strings.HasPrefix(rel, "..") {
			out = append(out, target)
			continue
		}
		out = append(out, filepath.Join(toRoot, rel))
	}
	return out
}

func latencyMS(start, end time.Time) int {
	ms := int(end.Sub(start).Milliseconds())
	if ms < 0 {
		return 0
	}
	return ms
}

// String renders a credential-free summary of RequestConfig for logs/debugging.
func (c RequestConfig) String() string {
	return fmt.Sprintf("RequestConfig{ref=%q, delta=%t, reconcile=%t}", c.Ref, len(c.FileTargets) > 0, c.Reconcile)
}
