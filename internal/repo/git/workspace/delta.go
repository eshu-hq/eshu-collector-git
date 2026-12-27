// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
)

// Closed delta fallback reasons matching Eshu core's delta telemetry vocabulary.
const (
	DeltaFallbackNoBaseline           = "no_baseline"
	DeltaFallbackForcedReconcile      = "forced_reconcile"
	DeltaFallbackDefaultBranchChanged = "default_branch_changed"
	DeltaFallbackBaselineMissing      = "baseline_commit_missing"
	DeltaFallbackDeltaExceedsBaseHalf = "delta_exceeds_base_half"

	deltaGrowthValveRatio = 0.5
)

// DeltaResult describes a computed Git delta or its fallback reason when a full
// snapshot must be taken instead.
type DeltaResult struct {
	Delta                bool
	ChangedFileTargets   []string
	DeletedRelativePaths []string
	BaselineCommitSHA    string
	UnionBaseCommitSHA   string
	BaseTouchedRatio     float64
	FallbackReason       string
}

// IsEmpty reports whether no paths changed or were deleted.
func (d DeltaResult) IsEmpty() bool {
	return len(d.ChangedFileTargets) == 0 && len(d.DeletedRelativePaths) == 0
}

// ResolveDelta computes a cumulative Git delta from activeCommit and
// unionBaseCommit to headCommit, enforcing the 50% base-half growth valve and
// returning a closed FallbackReason whenever a full snapshot is required.
func ResolveDelta(
	ctx context.Context,
	repoPath string,
	activeCommit string,
	unionBaseCommit string,
	headCommit string,
	forceReconcile bool,
	defaultBranchChanged bool,
) DeltaResult {
	return resolveDelta(ctx, repoPath, activeCommit, unionBaseCommit, headCommit, forceReconcile, defaultBranchChanged, false)
}

// ResolveIncrementalDelta computes an incremental Git delta over
// activeCommit..headCommit while enforcing the 50% cumulative growth valve via
// a metadata-only diff of unionBaseCommit..headCommit against unionBaseCommit's
// tracked file count.
func ResolveIncrementalDelta(
	ctx context.Context,
	repoPath string,
	activeCommit string,
	unionBaseCommit string,
	headCommit string,
	forceReconcile bool,
	defaultBranchChanged bool,
) DeltaResult {
	return resolveDelta(ctx, repoPath, activeCommit, unionBaseCommit, headCommit, forceReconcile, defaultBranchChanged, true)
}

func resolveDelta(
	ctx context.Context,
	repoPath string,
	activeCommit string,
	unionBaseCommit string,
	headCommit string,
	forceReconcile bool,
	defaultBranchChanged bool,
	incremental bool,
) DeltaResult {
	activeCommit = strings.TrimSpace(activeCommit)
	unionBaseCommit = strings.TrimSpace(unionBaseCommit)
	headCommit = strings.TrimSpace(headCommit)

	switch {
	case forceReconcile:
		return DeltaResult{FallbackReason: DeltaFallbackForcedReconcile}
	case defaultBranchChanged:
		return DeltaResult{FallbackReason: DeltaFallbackDefaultBranchChanged}
	case activeCommit == "" || headCommit == "":
		return DeltaResult{FallbackReason: DeltaFallbackNoBaseline}
	}
	if unionBaseCommit == "" {
		unionBaseCommit = activeCommit
	}
	if !commitExists(ctx, repoPath, activeCommit) || !commitExists(ctx, repoPath, unionBaseCommit) {
		return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
	}

	var (
		delta             DeltaResult
		cumulativeTouched int
		err               error
	)
	if incremental {
		delta, err = DiffDelta(ctx, repoPath, activeCommit, headCommit)
		if err != nil {
			return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
		}
		cumulativeTouched = len(delta.ChangedFileTargets) + len(delta.DeletedRelativePaths)
		if cumulativeTouched > 0 && activeCommit != unionBaseCommit {
			cumulativeTouched, err = gitDiffNameOnlyCount(ctx, repoPath, unionBaseCommit, headCommit)
			if err != nil {
				return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
			}
		}
	} else {
		delta, err = DiffDelta(ctx, repoPath, unionBaseCommit, headCommit)
		if err != nil {
			return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
		}
		if activeCommit != unionBaseCommit {
			sinceActive, err := DiffDelta(ctx, repoPath, activeCommit, headCommit)
			if err != nil {
				return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
			}
			delta.DeletedRelativePaths = sortUniquePaths(append(delta.DeletedRelativePaths, sinceActive.DeletedRelativePaths...))
		}
		cumulativeTouched = len(delta.ChangedFileTargets) + len(delta.DeletedRelativePaths)
	}
	if cumulativeTouched == 0 {
		delta.Delta = true
		delta.BaselineCommitSHA = activeCommit
		delta.UnionBaseCommitSHA = unionBaseCommit
		return delta
	}
	baseFiles, err := gitTreeFileCount(ctx, repoPath, unionBaseCommit)
	if err != nil {
		return DeltaResult{FallbackReason: DeltaFallbackBaselineMissing}
	}
	ratio := float64(cumulativeTouched) / float64(max(baseFiles, 1))
	if float64(cumulativeTouched) >= deltaGrowthValveRatio*float64(baseFiles) {
		return DeltaResult{
			BaseTouchedRatio: ratio,
			FallbackReason:   DeltaFallbackDeltaExceedsBaseHalf,
		}
	}
	delta.Delta = true
	delta.BaselineCommitSHA = activeCommit
	delta.UnionBaseCommitSHA = unionBaseCommit
	delta.BaseTouchedRatio = ratio
	return delta
}

// DiffDelta runs `git diff --name-status -z --find-renames oldRef newRef` and
// parses changed targets and deleted relative paths.
func DiffDelta(ctx context.Context, repoPath, oldRef, newRef string) (DeltaResult, error) {
	out, err := runGit(ctx, repoPath, Credentials{},
		"diff", "--name-status", "-z", "--find-renames", oldRef, newRef,
	)
	if err != nil {
		return DeltaResult{}, err
	}
	return ParseGitDiffNameStatusDelta(repoPath, out), nil
}

// ParseGitDiffNameStatusDelta parses `git diff --name-status -z` output into
// absolute changed targets under repoPath and slash-normalized deleted paths.
func ParseGitDiffNameStatusDelta(repoPath string, output string) DeltaResult {
	fields := strings.Split(output, "\x00")
	changed := make([]string, 0)
	deleted := make([]string, 0)
	for i := 0; i < len(fields); {
		status := strings.TrimSpace(fields[i])
		i++
		if status == "" {
			continue
		}
		if i >= len(fields) {
			break
		}
		oldPath := NormalizeDeltaRelativePath(fields[i])
		i++
		if oldPath == "" {
			if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
				i++
			}
			continue
		}
		switch status[0] {
		case 'D':
			deleted = append(deleted, oldPath)
		case 'R':
			deleted = append(deleted, oldPath)
			if i >= len(fields) {
				continue
			}
			newPath := NormalizeDeltaRelativePath(fields[i])
			i++
			if newPath != "" {
				changed = append(changed, filepath.Join(repoPath, filepath.FromSlash(newPath)))
			}
		case 'C':
			if i >= len(fields) {
				continue
			}
			newPath := NormalizeDeltaRelativePath(fields[i])
			i++
			if newPath != "" {
				changed = append(changed, filepath.Join(repoPath, filepath.FromSlash(newPath)))
			}
		default:
			changed = append(changed, filepath.Join(repoPath, filepath.FromSlash(oldPath)))
		}
	}
	return DeltaResult{
		ChangedFileTargets:   sortUniquePaths(changed),
		DeletedRelativePaths: sortUniquePaths(deleted),
	}
}

// NormalizeDeltaRelativePath cleans a repo-relative path and rejects traversal
// or .git metadata paths.
func NormalizeDeltaRelativePath(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if p == "." || p == "" || strings.HasPrefix(p, "../") || p == ".." {
		return ""
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, ".git/") || p == ".git" {
		return ""
	}
	return p
}

func commitExists(ctx context.Context, repoPath, commit string) bool {
	_, err := runGit(ctx, repoPath, Credentials{}, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

func gitDiffNameOnlyCount(ctx context.Context, repoPath, oldRef, newRef string) (int, error) {
	out, err := runGit(ctx, repoPath, Credentials{}, "diff", "--name-only", "-z", oldRef, newRef)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, p := range strings.Split(out, "\x00") {
		if NormalizeDeltaRelativePath(p) != "" {
			count++
		}
	}
	return count, nil
}

func gitTreeFileCount(ctx context.Context, repoPath, commit string) (int, error) {
	out, err := runGit(ctx, repoPath, Credentials{}, "ls-tree", "-r", "--name-only", "-z", commit)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			count++
		}
	}
	return count, nil
}

func sortUniquePaths(values []string) []string {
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
