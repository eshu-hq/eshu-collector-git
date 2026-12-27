// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/token"
	"os"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// Input carries one repository snapshot's exact-pass inputs. GoFiles must
// be the full discovered file set (absolute paths) so delta syncs still
// type-check complete packages; when empty, Go files are derived from the
// parsed files.
type Input struct {
	RepoPath    string
	ParsedFiles []map[string]any
	GoFiles     []string
	SCIPCovered map[string]bool
}

// Result summarizes one Run for telemetry and logging.
type Result struct {
	Ran            bool
	CoveredFiles   map[string]bool
	FileBlockers   map[string][]string
	ScopeBlockers  []string
	EdgesByKind    map[string]int
	Implements     int
	IncompletePkgs int
}

// EnabledFlag resolves the tri-state go_types_enabled flag: absent means
// enabled, explicit false disables.
func EnabledFlag(flag *bool) bool {
	return flag == nil || *flag
}

// Run executes the pure-Go go/types pass and mutates Input.ParsedFiles in
// place. It is a no-op for repositories without Go files.
func Run(in Input) Result {
	result := Result{
		CoveredFiles: map[string]bool{},
		FileBlockers: map[string][]string{},
		EdgesByKind:  map[string]int{},
	}
	if strings.TrimSpace(in.RepoPath) == "" {
		return result
	}
	goFiles := in.GoFiles
	if len(goFiles) == 0 {
		for _, parsed := range in.ParsedFiles {
			if abs := exactutil.AbsolutePath(in.RepoPath, parsed); strings.HasSuffix(strings.ToLower(abs), ".go") {
				goFiles = append(goFiles, abs)
			}
		}
	} else {
		// Copy to avoid mutating the caller's slice backing array order.
		goFiles = append([]string(nil), goFiles...)
	}
	hasGo := false
	for _, candidate := range goFiles {
		if strings.HasSuffix(strings.ToLower(candidate), ".go") {
			hasGo = true
			break
		}
	}
	if !hasGo {
		return result
	}
	result.Ran = true

	parsedByRel := exactutil.IndexByRelativePath(in.RepoPath, in.ParsedFiles)
	fset := token.NewFileSet()
	files := loadFiles(in.RepoPath, goFiles, parsedByRel, fset)

	blockerSets := map[string]map[string]bool{}
	addBlockers := func(rel string, codes ...string) {
		set := blockerSets[rel]
		if set == nil {
			set = map[string]bool{}
			blockerSets[rel] = set
		}
		for _, code := range codes {
			if code != "" {
				set[code] = true
			}
		}
	}
	assemblyDirs := assemblyDirectories(files)
	for _, fd := range files {
		addBlockers(fd.rel, scanBlockers(fd)...)
		if assemblyDirs[fd.dir] {
			addBlockers(fd.rel, BlockerAssemblyUnresolved)
		}
		if fd.parseErr {
			addBlockers(fd.rel, BlockerTypesIncomplete)
		}
	}

	groups := buildGroups(files)
	imp := newRepoImporter(fset, groups)
	checkGroups(fset, groups, imp)

	coveredGroups := map[*pkgGroup]bool{}
	for _, group := range groups {
		if group.incomplete(imp) {
			result.IncompletePkgs++
			for _, fd := range group.files {
				addBlockers(fd.rel, BlockerTypesIncomplete)
			}
			continue
		}
		coveredGroups[group] = true
	}

	// A validated prebuilt .scip artifact clears only go_types_incomplete
	// for files it covers; dynamic blockers are never cleared.
	for rel := range in.SCIPCovered {
		if set := blockerSets[rel]; set != nil {
			delete(set, BlockerTypesIncomplete)
			if len(set) == 0 {
				delete(blockerSets, rel)
			}
		}
	}

	emitTypeEdges(in.RepoPath, fset, groups, files, imp.groupsByImport, result.EdgesByKind)
	result.Implements = emitTypeImplements(in.RepoPath, fset, groups, files, parsedByRel, imp)
	result.EdgesByKind["implements"] = result.Implements
	emitFrameworkRoots(fset, files)
	emitTestRoots(fset, files)

	for _, group := range groups {
		if !coveredGroups[group] {
			continue
		}
		for _, fd := range group.files {
			if fd.parsed != nil {
				exactutil.StampCovered(fd.parsed, "go_types")
				result.CoveredFiles[fd.rel] = true
			}
		}
	}

	scopeSet := map[string]bool{}
	for rel, set := range blockerSets {
		codes := make([]string, 0, len(set))
		for code := range set {
			codes = append(codes, code)
			scopeSet[code] = true
		}
		sort.Strings(codes)
		if len(codes) > 0 {
			result.FileBlockers[rel] = codes
		}
	}
	for code := range scopeSet {
		result.ScopeBlockers = append(result.ScopeBlockers, code)
	}
	sort.Strings(result.ScopeBlockers)

	for _, fd := range files {
		if fd.parsed == nil {
			continue
		}
		codes := result.FileBlockers[fd.rel]
		for _, ref := range exactutil.Entities(fd.parsed) {
			if len(codes) > 0 {
				exactutil.AppendUnique(ref.Item, "exactness_blockers", codes...)
			}
			if len(result.ScopeBlockers) > 0 {
				exactutil.AppendUnique(ref.Item, "scope_exactness_blockers", result.ScopeBlockers...)
			}
		}
	}
	// Parsed Go files with no loaded counterpart (for example a parse
	// failure) still receive the repo-wide scope blockers.
	if len(result.ScopeBlockers) > 0 {
		loaded := map[string]bool{}
		for _, fd := range files {
			loaded[fd.rel] = true
		}
		for rel, parsed := range parsedByRel {
			if loaded[rel] || !strings.HasSuffix(strings.ToLower(rel), ".go") {
				continue
			}
			for _, ref := range exactutil.Entities(parsed) {
				exactutil.AppendUnique(ref.Item, "scope_exactness_blockers", result.ScopeBlockers...)
			}
		}
	}
	return result
}

func assemblyDirectories(files []*fileData) map[string]bool {
	dirs := map[string]bool{}
	seen := map[string]bool{}
	for _, fd := range files {
		if seen[fd.dir] {
			continue
		}
		seen[fd.dir] = true
		entries, err := os.ReadDir(fd.dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(strings.ToLower(entry.Name()), ".s") {
				dirs[fd.dir] = true
				break
			}
		}
	}
	return dirs
}
