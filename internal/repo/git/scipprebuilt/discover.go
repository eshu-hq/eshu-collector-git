// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scipprebuilt

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// MaxSCIPArtifactBytes caps one prebuilt .scip artifact at 128 MiB.
const MaxSCIPArtifactBytes int64 = 128 << 20

// MaxSCIPArtifactsPerRepo caps discovered .scip artifacts per repository.
const MaxSCIPArtifactsPerRepo = 16

// Artifact sources recorded on the ingested telemetry counter.
const (
	SourceRepoLocal  = "repo_local"
	SourceConfigured = "configured_path"
)

// Bounded skip reasons recorded on the skipped telemetry counter.
const (
	ReasonOversize        = "oversize"
	ReasonCorruptProtobuf = "corrupt_protobuf"
	ReasonSymlinkEscaped  = "symlink_escaped"
	ReasonReadError       = "read_error"
	ReasonCapExceeded     = "cap_exceeded"
	ReasonEmptyIndex      = "empty_index"
	ReasonNoMatchingFiles = "no_matching_files"
)

// Artifact is one discovered prebuilt .scip file.
type Artifact struct {
	Path   string
	Source string
}

// Skip records one artifact (or candidate) that was not ingested.
type Skip struct {
	Path   string
	Reason string
}

// Discover finds prebuilt .scip artifacts from configured paths and the
// repo-local well-known locations. Repo-local candidates are checked
// outside .gitignore/defaultIgnoredDirs semantics so CI-dropped untracked
// artifacts are discovered; repo-local symlinks must resolve inside the
// canonical repoPath root. Results are sorted and capped deterministically.
func Discover(repoPath string, configured []string) ([]Artifact, []Skip) {
	canonicalRepo := canonicalPath(repoPath)
	seen := map[string]struct{}{}
	var artifacts []Artifact
	var skips []Skip
	add := func(path string, source string) {
		key := canonicalPath(path)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		artifacts = append(artifacts, Artifact{Path: path, Source: source})
	}

	for _, raw := range configured {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		path := raw
		if !filepath.IsAbs(path) {
			path = filepath.Join(repoPath, path)
		}
		path = filepath.Clean(path)
		info, err := os.Stat(path) // #nosec G304 -- configured artifact path from the collection request
		if err != nil || !info.Mode().IsRegular() {
			skips = append(skips, Skip{Path: path, Reason: ReasonReadError})
			continue
		}
		add(path, SourceConfigured)
	}

	for _, dir := range []string{"", ".eshu", ".scip"} {
		absDir := repoPath
		if dir != "" {
			absDir = filepath.Join(repoPath, dir)
		}
		// The well-known directory itself may be a symlink: resolve it
		// once (candidates are still resolved individually below so each
		// escaped candidate is recorded).
		dirEscaped := false
		if dir != "" {
			if resolvedDir, evalErr := filepath.EvalSymlinks(absDir); evalErr == nil && !pathInside(canonicalRepo, canonicalPath(resolvedDir)) {
				dirEscaped = true
			}
		}
		entries, err := os.ReadDir(absDir)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if strings.HasSuffix(strings.ToLower(entry.Name()), ".scip") {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			path := filepath.Join(absDir, name)
			info, err := os.Lstat(path)
			if err != nil {
				skips = append(skips, Skip{Path: path, Reason: ReasonReadError})
				continue
			}
			if info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			// Unconditionally resolve every candidate: this catches a
			// regular file reached through a symlinked .eshu/.scip dir
			// as well as a directly symlinked artifact.
			resolved, evalErr := filepath.EvalSymlinks(path)
			if evalErr != nil {
				skips = append(skips, Skip{Path: path, Reason: ReasonReadError})
				continue
			}
			if dirEscaped || !pathInside(canonicalRepo, canonicalPath(resolved)) {
				skips = append(skips, Skip{Path: path, Reason: ReasonSymlinkEscaped})
				continue
			}
			targetInfo, statErr := os.Stat(resolved)
			if statErr != nil || targetInfo.IsDir() {
				skips = append(skips, Skip{Path: path, Reason: ReasonReadError})
				continue
			}
			if !targetInfo.Mode().IsRegular() {
				skips = append(skips, Skip{Path: path, Reason: ReasonReadError})
				continue
			}
			add(path, SourceRepoLocal)
		}
	}

	sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Path < artifacts[j].Path })
	if len(artifacts) > MaxSCIPArtifactsPerRepo {
		for _, extra := range artifacts[MaxSCIPArtifactsPerRepo:] {
			skips = append(skips, Skip{Path: extra.Path, Reason: ReasonCapExceeded})
		}
		artifacts = artifacts[:MaxSCIPArtifactsPerRepo]
	}
	sort.Slice(skips, func(i, j int) bool {
		if skips[i].Path != skips[j].Path {
			return skips[i].Path < skips[j].Path
		}
		return skips[i].Reason < skips[j].Reason
	})
	return artifacts, skips
}

// Digests returns sorted SHA-256 hex digests folding artifact identity into
// freshness/preparse computations. Oversize artifacts fold their size
// instead of their bytes so the digest still changes when they change.
func Digests(artifacts []Artifact) []string {
	digests := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		digests = append(digests, artifactDigest(artifact.Path))
	}
	sort.Strings(digests)
	return digests
}

func missingDigest(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("missing:"+path)))
}

func unreadableDigest(path string, size int64) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("unreadable:%s:%d", path, size))))
}

func oversizeDigest(path string, size int64) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("oversize:%s:%d", path, size))))
}

func artifactDigest(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return missingDigest(path)
	}
	if info.Size() > MaxSCIPArtifactBytes {
		return oversizeDigest(path, info.Size())
	}
	if !info.Mode().IsRegular() {
		return unreadableDigest(path, info.Size())
	}
	f, err := os.Open(path) // #nosec G304 -- discovered artifact under the scanned repository
	if err != nil {
		return unreadableDigest(path, info.Size())
	}
	defer func() { _ = f.Close() }()
	fileInfo, statErr := f.Stat()
	if statErr != nil || !fileInfo.Mode().IsRegular() {
		return unreadableDigest(path, info.Size())
	}
	hash := sha256.New()
	written, copyErr := io.Copy(hash, io.LimitReader(f, MaxSCIPArtifactBytes+1))
	if copyErr != nil {
		return unreadableDigest(path, info.Size())
	}
	if written > MaxSCIPArtifactBytes {
		return oversizeDigest(path, written)
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func canonicalPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	if resolved, evalErr := filepath.EvalSymlinks(abs); evalErr == nil {
		return resolved
	}
	return abs
}

func pathInside(root string, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
