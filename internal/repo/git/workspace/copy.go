// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// CopyResult reports the outcome of a managed filesystem copy.
type CopyResult struct {
	TargetPath      string
	SourceCommitSHA string
}

// CopyManagedRepository materializes sourceRoot into targetRoot, enforcing
// .eshuignore / .gitignore (with git-tracked exception) and verifying every
// copied regular-file byte against the clean source commit when possible.
func CopyManagedRepository(ctx context.Context, sourceRoot, targetRoot string) (CopyResult, error) {
	beforeCommit := cleanWorktreeCommitSHA(ctx, sourceRoot)
	expectation := loadManagedCopyCommitExpectation(ctx, sourceRoot, beforeCommit)
	matchesCommit, err := copyRepositoryTreeWithExpectation(ctx, sourceRoot, targetRoot, expectation)
	if err != nil {
		return CopyResult{}, err
	}
	result := CopyResult{TargetPath: targetRoot}
	if expectation != nil && matchesCommit {
		result.SourceCommitSHA = beforeCommit
	}
	return result, nil
}

func cleanWorktreeCommitSHA(ctx context.Context, sourcePath string) string {
	clean, err := IsCleanWorktree(ctx, sourcePath)
	if err != nil || !clean {
		return ""
	}
	sha, err := HeadCommitSHA(ctx, sourcePath)
	if err != nil {
		return ""
	}
	return sha
}

func gitTrackedFiles(ctx context.Context, gitDir string) (map[string]struct{}, bool) {
	out, err := newGitCommand(ctx, "-C", gitDir, "ls-files", "-z").Output()
	if err != nil {
		return nil, false
	}
	tracked := make(map[string]struct{})
	for _, rel := range strings.Split(string(out), "\x00") {
		if rel != "" {
			tracked[filepath.ToSlash(rel)] = struct{}{}
		}
	}
	return tracked, true
}

func copyRepositoryTreeWithExpectation(
	ctx context.Context,
	sourceRoot string,
	targetRoot string,
	expectation *managedCopyCommitExpectation,
) (bool, error) {
	sourceRoot, err := filepath.Abs(sourceRoot)
	if err != nil {
		return false, fmt.Errorf("resolve source repo %q: %w", sourceRoot, err)
	}
	info, err := os.Stat(sourceRoot)
	if err != nil {
		return false, fmt.Errorf("stat source repo %q: %w", sourceRoot, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("source repo %q is not a directory", sourceRoot)
	}
	if err := ValidateDistinctTargetDir(sourceRoot, targetRoot); err != nil {
		return false, fmt.Errorf("validate target repo: %w", err)
	}
	source, err := openManagedCopySourceRoot(sourceRoot)
	if err != nil {
		return false, err
	}
	defer func() { _ = source.Close() }()

	if err := os.RemoveAll(targetRoot); err != nil {
		return false, fmt.Errorf("reset target repo %q: %w", targetRoot, err)
	}
	if err := os.MkdirAll(targetRoot, 0o750); err != nil { // #nosec G301 -- internal managed workspace directory
		return false, fmt.Errorf("create target repo %q: %w", targetRoot, err)
	}

	ignoreCaches := newCollectorIgnoreCaches()
	ignoreCaches.tracked = &collectorTrackedResolver{
		resolve:   func(gitRoot string) (map[string]struct{}, bool) { return gitTrackedFiles(ctx, gitRoot) },
		walkRoot:  sourceRoot,
		ctx:       ctx,
		rootByDir: make(map[string]string),
		setByRoot: make(map[string]map[string]struct{}),
	}

	copyMatchesCommit := expectation != nil
	controlMatchesCommit, err := expectation.bindEshuignoreControl(source, sourceRoot, sourceRoot, ignoreCaches.eshuignore)
	if err != nil {
		return false, err
	}
	copyMatchesCommit = copyMatchesCommit && controlMatchesCommit

	walkErr := filepath.WalkDir(sourceRoot, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			copyMatchesCommit = false
			expectation.invalidate()
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if current == sourceRoot {
			return nil
		}
		rel, err := filepath.Rel(sourceRoot, current)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(filepath.Clean(rel))
		name := entry.Name()
		if err := source.TrimToParent(rel); err != nil {
			return err
		}
		if shouldSkipFilesystemEntry(sourceRoot, current, rel, name, entry.IsDir(), ignoreCaches) {
			expectation.dischargeSkippedPath(rel, entry.IsDir())
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if !expectation.dischargeSymlink(rel) {
				copyMatchesCommit = false
			}
			return nil
		}
		targetPath := filepath.Join(targetRoot, filepath.FromSlash(rel))
		if entry.IsDir() {
			if err := source.PinDirectory(rel); err != nil {
				return err
			}
			controlOK, err := expectation.bindEshuignoreControl(source, sourceRoot, current, ignoreCaches.eshuignore)
			if err != nil {
				return err
			}
			copyMatchesCommit = copyMatchesCommit && controlOK
			return os.MkdirAll(targetPath, 0o750) // #nosec G301 -- internal managed workspace directory tree
		}
		fileMatches, err := copyRepositoryFile(source, sourceRoot, current, targetPath, rel, expectation)
		if err != nil {
			copyMatchesCommit = false
			expectation.invalidate()
			return nil
		}
		copyMatchesCommit = copyMatchesCommit && fileMatches
		return nil
	})
	return copyMatchesCommit && expectation.complete(), walkErr
}

func shouldSkipFilesystemEntry(
	repoRoot string,
	fullPath string,
	rel string,
	name string,
	isDir bool,
	caches collectorIgnoreCaches,
) bool {
	if name == ".DS_Store" {
		return true
	}
	if strings.HasPrefix(name, ".") && !preserveFilesystemHiddenPath(rel) {
		return true
	}
	if isCollectorEshuignoredInRepo(repoRoot, fullPath, caches.eshuignore) {
		return true
	}
	ignoreRoot := caches.tracked.ignoreRootFor(fullPath, repoRoot)
	if isCollectorGitignoredInRepo(ignoreRoot, fullPath, caches.gitignore) &&
		!caches.tracked.trackedFile(fullPath) {
		return true
	}
	if isDir {
		probePath := filepath.Join(fullPath, "__eshu_dir_probe__")
		if isCollectorEshuignoredInRepo(repoRoot, probePath, caches.eshuignore) {
			return true
		}
		if isCollectorGitignoredInRepo(caches.tracked.ignoreRootFor(probePath, repoRoot), probePath, caches.gitignore) &&
			!caches.tracked.trackedUnderDir(fullPath) {
			return true
		}
	}
	return rel == "."
}

type collectorIgnoreCaches struct {
	gitignore  map[string]*collectorGitignoreSpec
	eshuignore map[string]*collectorGitignoreSpec
	tracked    *collectorTrackedResolver
}

func newCollectorIgnoreCaches() collectorIgnoreCaches {
	return collectorIgnoreCaches{
		gitignore:  make(map[string]*collectorGitignoreSpec),
		eshuignore: make(map[string]*collectorGitignoreSpec),
	}
}

func warnGitTrackedFilesUnavailable(ctx context.Context, logger *slog.Logger, gitDir string) {
	if logger == nil {
		return
	}
	logger.WarnContext(ctx, "git tracked files unavailable during managed copy",
		slog.String("repo_path", filepath.Base(gitDir)),
	)
}

func hasGitDirMarker(dir string) bool {
	return HasGitMarker(dir)
}
