// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/deadline"
)

// Clone clones remoteURL into targetDir using creds supplied from stdin config.
// targetDir must not already exist; on failure only the newly created partial
// targetDir is removed so pre-existing directories are never deleted.
func Clone(
	ctx context.Context,
	remoteURL string,
	targetDir string,
	ref string,
	opts GitOptions,
	creds Credentials,
) error {
	remoteURL = strings.TrimSpace(remoteURL)
	if err := ValidateRemoteURL(remoteURL, creds); err != nil {
		return fmt.Errorf("workspace clone: %w", err)
	}
	canonTarget, err := CanonicalPath(targetDir)
	if err != nil {
		return fmt.Errorf("workspace clone: %w", err)
	}
	if canonTarget == filepath.Dir(canonTarget) {
		return fmt.Errorf("workspace clone: %w: target must not be filesystem root", ErrUnsafeTargetDir)
	}
	if _, statErr := os.Lstat(canonTarget); statErr == nil {
		return fmt.Errorf("workspace clone: %w: target directory already exists", ErrUnsafeTargetDir)
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("workspace clone: stat target dir: %w", statErr)
	}
	if err := os.MkdirAll(filepath.Dir(canonTarget), 0o750); err != nil { // #nosec G301 -- internal git checkout parent directory
		return fmt.Errorf("workspace clone: create parent dir: %w", err)
	}
	args := []string{"clone", "--single-branch"}
	if opts.CloneDepth > 0 {
		args = append(args, fmt.Sprintf("--depth=%d", opts.CloneDepth))
	}
	if branch := strings.TrimSpace(ref); branch != "" {
		if _, err := git.NormalizeGitBranchName(branch); err != nil {
			return fmt.Errorf("workspace clone: %w", err)
		}
		args = append(args, "--branch", branch)
	}
	args = append(args, "--", remoteURL, canonTarget)

	cloneLimit, _ := opts.Deadlines.For(deadline.Clone)
	runCtx, cancel := context.WithTimeout(ctx, cloneLimit)
	defer cancel()

	if _, err := runGit(runCtx, "", creds, args...); err != nil {
		_ = os.RemoveAll(canonTarget)
		return err
	}
	return nil
}

// FetchAndCheckout fetches ref (or default HEAD when ref is empty) into an
// existing checkout and checks out FETCH_HEAD cleanly.
func FetchAndCheckout(
	ctx context.Context,
	repoPath string,
	ref string,
	opts GitOptions,
	creds Credentials,
) (string, error) {
	fetchLimit, _ := opts.Deadlines.For(deadline.Fetch)
	fetchCtx, cancel := context.WithTimeout(ctx, fetchLimit)
	defer cancel()

	args := []string{"fetch", "--prune", "origin"}
	if opts.CloneDepth > 0 {
		args = append(args, fmt.Sprintf("--depth=%d", opts.CloneDepth))
	}
	if trimmed := strings.TrimSpace(ref); trimmed != "" {
		if _, err := git.NormalizeGitBranchName(trimmed); err != nil {
			return "", fmt.Errorf("workspace fetch: %w", err)
		}
		args = append(args, trimmed)
	}
	if _, err := runGit(fetchCtx, repoPath, creds, args...); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, repoPath, creds, "checkout", "--force", "FETCH_HEAD"); err != nil {
		return "", err
	}
	return HeadCommitSHA(ctx, repoPath)
}

// HeadCommitSHA returns the full 40- or 64-hex commit SHA of HEAD in repoPath,
// or empty string when repoPath is not a git repository or has no commits.
func HeadCommitSHA(ctx context.Context, repoPath string) (string, error) {
	out, err := runGit(ctx, repoPath, Credentials{}, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// IsCleanWorktree reports whether repoPath has no untracked or modified files.
func IsCleanWorktree(ctx context.Context, repoPath string) (bool, error) {
	out, err := runGit(ctx, repoPath, Credentials{}, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) == "", nil
}

// HasGitmodules reports whether repoPath contains a regular .gitmodules file.
func HasGitmodules(repoPath string) bool {
	info, err := os.Stat(filepath.Join(repoPath, ".gitmodules"))
	return err == nil && info.Mode().IsRegular()
}

// RemoteGitRefs queries origin refs via ls-remote.
func RemoteGitRefs(ctx context.Context, repoPath string, creds Credentials) ([]git.GitRef, error) {
	out, err := runGit(ctx, repoPath, creds, "ls-remote", "--symref", "origin", "HEAD", "refs/heads/*", "refs/tags/*")
	if err != nil {
		return nil, err
	}
	return git.ParseRemoteGitRefs(out)
}

// HasGitMarker reports whether dir contains a .git directory or file.
func HasGitMarker(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	if err != nil {
		return false
	}
	return info.IsDir() || info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0
}
