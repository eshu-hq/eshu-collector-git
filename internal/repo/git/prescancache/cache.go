// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package prescancache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	parser "github.com/eshu-hq/eshu-parser"
)

const (
	// SchemaVersion is the on-disk schema version for per-repo pre-scan caches.
	SchemaVersion = 1
	// CacheDirName is the directory storing per-repo pre-scan caches.
	CacheDirName = ".eshu-prescan-cache"
)

// FileStat records size and mtime of one pre-scan input file so disk drift
// invalidates stale cached entries automatically.
type FileStat struct {
	Size          int64 `json:"size"`
	MtimeUnixNano int64 `json:"mtime_unix_nano"`
}

// RepoCache stores stat-validated ImportsMap and Go semantic pre-scan outputs
// for one repository. ImportFileStats and GoFileStats are tracked independently
// so updating one pass never masks disk drift in the other.
type RepoCache struct {
	Version              int                                            `json:"version"`
	RepoRoot             string                                         `json:"repo_root"`
	GoModDigest          string                                         `json:"go_mod_digest"`
	ParserVersion        string                                         `json:"parser_version"`
	HeadCommitSHA        string                                         `json:"head_commit_sha,omitempty"`
	ImportFileStats      map[string]FileStat                            `json:"import_file_stats,omitempty"`
	GoFileStats          map[string]FileStat                            `json:"go_file_stats,omitempty"`
	ImportNamesByRelPath map[string][]string                            `json:"import_names_by_rel_path"`
	GoSemanticRootsByRel map[string]parser.GoPackageSemanticRootOptions `json:"go_semantic_roots_by_rel,omitempty"`
}

// RepoKey returns a deterministic filename-safe key for repoRoot.
func RepoKey(repoRoot string) string {
	sum := sha256.Sum256([]byte(cleanRepoRoot(repoRoot)))
	return hex.EncodeToString(sum[:])
}

// CachePath returns the atomic cache file path for repoRoot inside cacheDir.
func CachePath(cacheDir, repoRoot string) string {
	return filepath.Join(cacheDir, RepoKey(repoRoot)+".json")
}

// ComputeGoModDigest hashes all go.mod files discovered under repoRoot (plus
// <repoRoot>/go.mod if present) so any module-path change invalidates cached
// Go semantic roots cleanly.
func ComputeGoModDigest(repoRoot string, discoveredAbsPaths []string) (string, error) {
	resolvedRoot := cleanRepoRoot(repoRoot)
	goModSet := make(map[string]string)
	addCandidate := func(absPath string) {
		if filepath.Base(absPath) != "go.mod" {
			return
		}
		rel, err := relSlashPath(resolvedRoot, absPath)
		if err != nil {
			return
		}
		goModSet[rel] = absPath
	}
	for _, p := range discoveredAbsPaths {
		addCandidate(p)
	}
	rootGoMod := filepath.Join(resolvedRoot, "go.mod")
	if info, err := os.Stat(rootGoMod); err == nil && info.Mode().IsRegular() {
		addCandidate(rootGoMod)
	}
	rels := make([]string, 0, len(goModSet))
	for rel := range goModSet {
		rels = append(rels, rel)
	}
	sort.Strings(rels)

	h := sha256.New()
	for _, rel := range rels {
		data, err := os.ReadFile(goModSet[rel]) // #nosec G304 -- go.mod under indexed repo root
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", fmt.Errorf("read go.mod %q: %w", goModSet[rel], err)
		}
		_, _ = h.Write([]byte(rel))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// NewEmpty constructs an initialized empty RepoCache.
func NewEmpty(repoRoot, goModDigest, parserVersion string) *RepoCache {
	return &RepoCache{
		Version:              SchemaVersion,
		RepoRoot:             cleanRepoRoot(repoRoot),
		GoModDigest:          goModDigest,
		ParserVersion:        parserVersion,
		ImportFileStats:      make(map[string]FileStat),
		GoFileStats:          make(map[string]FileStat),
		ImportNamesByRelPath: make(map[string][]string),
		GoSemanticRootsByRel: make(map[string]parser.GoPackageSemanticRootOptions),
	}
}

// Load reads and validates a RepoCache from cacheDir.
func Load(cacheDir, repoRoot, goModDigest, parserVersion string) (*RepoCache, bool) {
	if strings.TrimSpace(cacheDir) == "" || strings.TrimSpace(repoRoot) == "" {
		return nil, false
	}
	resolvedRoot := cleanRepoRoot(repoRoot)
	raw, err := os.ReadFile(CachePath(cacheDir, resolvedRoot)) // #nosec G304 -- internal cache path under cacheDir
	if err != nil {
		return nil, false
	}
	var c RepoCache
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, false
	}
	if c.Version != SchemaVersion ||
		cleanRepoRoot(c.RepoRoot) != resolvedRoot ||
		c.GoModDigest != goModDigest ||
		c.ParserVersion != parserVersion {
		return nil, false
	}
	if c.ImportFileStats == nil {
		c.ImportFileStats = make(map[string]FileStat)
	}
	if c.GoFileStats == nil {
		c.GoFileStats = make(map[string]FileStat)
	}
	if c.ImportNamesByRelPath == nil {
		c.ImportNamesByRelPath = make(map[string][]string)
	}
	if c.GoSemanticRootsByRel == nil {
		c.GoSemanticRootsByRel = make(map[string]parser.GoPackageSemanticRootOptions)
	}
	return &c, true
}

// LoadForDelta loads a RepoCache and rejects commit-mismatched caches when
// expectedBaselineCommitSHA is non-empty.
func LoadForDelta(cacheDir, repoRoot, goModDigest, parserVersion, expectedBaselineCommitSHA string) (*RepoCache, bool) {
	c, ok := Load(cacheDir, repoRoot, goModDigest, parserVersion)
	if !ok {
		return nil, false
	}
	expected := strings.TrimSpace(expectedBaselineCommitSHA)
	if expected != "" && strings.TrimSpace(c.HeadCommitSHA) != "" && strings.TrimSpace(c.HeadCommitSHA) != expected {
		return nil, false
	}
	return c, true
}

// Save writes c atomically into cacheDir via temp-file + rename.
func Save(cacheDir string, c *RepoCache) error {
	if strings.TrimSpace(cacheDir) == "" || c == nil || strings.TrimSpace(c.RepoRoot) == "" {
		return nil
	}
	if err := os.MkdirAll(cacheDir, 0o750); err != nil { // #nosec G301 -- internal cache directory
		return fmt.Errorf("create prescan cache dir %q: %w", cacheDir, err)
	}
	c.Version = SchemaVersion
	c.RepoRoot = cleanRepoRoot(c.RepoRoot)
	payload, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("marshal prescan cache: %w", err)
	}
	tmp, err := os.CreateTemp(cacheDir, ".prescan-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp prescan cache: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpPath) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod temp prescan cache: %w", err)
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write temp prescan cache: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp prescan cache: %w", err)
	}
	if err := os.Rename(tmpPath, CachePath(cacheDir, c.RepoRoot)); err != nil {
		cleanup()
		return fmt.Errorf("rename prescan cache: %w", err)
	}
	return nil
}

// DiffFiles compares currentPaths on disk against cachedStats and returns the
// absolute paths that were added or modified, the relative slash paths deleted,
// and the fresh stat map for all currentPaths.
func DiffFiles(
	repoRoot string,
	cachedStats map[string]FileStat,
	currentPaths []string,
) (changedAbs []string, deletedRels []string, currentStats map[string]FileStat, ok bool) {
	resolvedRoot := cleanRepoRoot(repoRoot)
	currentStats = make(map[string]FileStat, len(currentPaths))
	for _, absPath := range currentPaths {
		rel, err := relSlashPath(resolvedRoot, absPath)
		if err != nil {
			return nil, nil, nil, false
		}
		info, err := os.Stat(absPath)
		if err != nil || !info.Mode().IsRegular() {
			return nil, nil, nil, false
		}
		st := FileStat{Size: info.Size(), MtimeUnixNano: info.ModTime().UnixNano()}
		currentStats[rel] = st
		prev, existed := cachedStats[rel]
		if !existed || prev != st {
			changedAbs = append(changedAbs, absPath)
		}
	}
	for rel := range cachedStats {
		if _, present := currentStats[rel]; !present {
			deletedRels = append(deletedRels, rel)
		}
	}
	sort.Strings(changedAbs)
	sort.Strings(deletedRels)
	return changedAbs, deletedRels, currentStats, true
}

// UpdateImportNames replaces the cached symbol list for every scannedPath (and
// clears deletedRels) using partialImports produced by pre-scanning scannedPaths.
func UpdateImportNames(
	repoRoot string,
	byRel map[string][]string,
	scannedPaths []string,
	deletedRels []string,
	partialImports map[string][]string,
) {
	resolvedRoot := cleanRepoRoot(repoRoot)
	for _, rel := range deletedRels {
		delete(byRel, rel)
	}
	scannedSet := make(map[string]struct{}, len(scannedPaths))
	for _, absPath := range scannedPaths {
		if rel, err := relSlashPath(resolvedRoot, absPath); err == nil {
			scannedSet[rel] = struct{}{}
			delete(byRel, rel)
		}
	}
	perFile := make(map[string]map[string]struct{}, len(scannedSet))
	for name, paths := range partialImports {
		for _, absPath := range paths {
			rel, err := relSlashPath(resolvedRoot, absPath)
			if err != nil {
				continue
			}
			if _, ok := scannedSet[rel]; !ok {
				continue
			}
			set := perFile[rel]
			if set == nil {
				set = make(map[string]struct{})
				perFile[rel] = set
			}
			set[name] = struct{}{}
		}
	}
	for rel, nameSet := range perFile {
		names := make([]string, 0, len(nameSet))
		for name := range nameSet {
			names = append(names, name)
		}
		sort.Strings(names)
		byRel[rel] = names
	}
}

// BuildImportsMap reconstructs a deterministically sorted ImportsMap keyed by
// symbol name with absolute paths under repoRoot.
func BuildImportsMap(repoRoot string, byRel map[string][]string) map[string][]string {
	resolvedRoot := cleanRepoRoot(repoRoot)
	out := make(map[string][]string)
	for rel, names := range byRel {
		absPath := filepath.Join(resolvedRoot, filepath.FromSlash(rel))
		for _, name := range names {
			out[name] = append(out[name], absPath)
		}
	}
	for _, paths := range out {
		slices.Sort(paths)
	}
	return out
}

// StoreGoSemanticRoots converts absolute-keyed GoPackageSemanticRoots to
// repo-relative slash directory keys for on-disk persistence.
func StoreGoSemanticRoots(repoRoot string, roots parser.GoPackageSemanticRoots) map[string]parser.GoPackageSemanticRootOptions {
	resolvedRoot := cleanRepoRoot(repoRoot)
	out := make(map[string]parser.GoPackageSemanticRootOptions, len(roots))
	for absDir, opts := range roots {
		rel, err := relSlashPath(resolvedRoot, absDir)
		if err != nil {
			continue
		}
		out[rel] = opts
	}
	return out
}

// RestoreGoSemanticRoots converts persisted relative directory keys back to
// absolute GoPackageSemanticRoots under repoRoot.
func RestoreGoSemanticRoots(repoRoot string, relRoots map[string]parser.GoPackageSemanticRootOptions) parser.GoPackageSemanticRoots {
	resolvedRoot := cleanRepoRoot(repoRoot)
	out := make(parser.GoPackageSemanticRoots, len(relRoots))
	for rel, opts := range relRoots {
		if rel == "." {
			out[resolvedRoot] = opts
			continue
		}
		out[filepath.Join(resolvedRoot, filepath.FromSlash(rel))] = opts
	}
	return out
}

func cleanRepoRoot(repoRoot string) string {
	abs, err := filepath.Abs(strings.TrimSpace(repoRoot))
	if err != nil {
		return filepath.Clean(strings.TrimSpace(repoRoot))
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func relSlashPath(resolvedRoot, absPath string) (string, error) {
	cleanPath := cleanRepoRoot(absPath)
	rel, err := filepath.Rel(resolvedRoot, cleanPath)
	if err != nil {
		return "", err
	}
	slashed := filepath.ToSlash(filepath.Clean(rel))
	if strings.HasPrefix(slashed, "../") || slashed == ".." {
		return "", fmt.Errorf("path %q outside repo root %q", absPath, resolvedRoot)
	}
	return slashed, nil
}
