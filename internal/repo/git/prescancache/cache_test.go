// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package prescancache

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	parser "github.com/eshu-hq/eshu-parser"
)

func TestSaveLoadAndValidationGuards(t *testing.T) {
	t.Parallel()

	cacheDir := t.TempDir()
	repoRoot := t.TempDir()
	goModPath := filepath.Join(repoRoot, "go.mod")
	if err := os.WriteFile(goModPath, []byte("module example.com/app\n\ngo 1.26\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	digest, err := ComputeGoModDigest(repoRoot, []string{goModPath})
	if err != nil || digest == "" {
		t.Fatalf("ComputeGoModDigest() = (%q, %v)", digest, err)
	}

	c := NewEmpty(repoRoot, digest, "parser-v1")
	c.HeadCommitSHA = "commit-a"
	c.ImportNamesByRelPath["a.py"] = []string{"Alpha", "Beta"}
	c.ImportFileStats["a.py"] = FileStat{Size: 12, MtimeUnixNano: 100}
	c.GoSemanticRootsByRel = StoreGoSemanticRoots(repoRoot, parser.GoPackageSemanticRoots{
		repoRoot: {ImportPath: "example.com/app"},
	})
	if err := Save(cacheDir, c); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, ok := LoadForDelta(cacheDir, repoRoot, digest, "parser-v1", "commit-a")
	if !ok {
		t.Fatal("LoadForDelta(matching) = false, want true")
	}
	if !reflect.DeepEqual(loaded.ImportNamesByRelPath["a.py"], []string{"Alpha", "Beta"}) {
		t.Fatalf("ImportNamesByRelPath = %v, want [Alpha Beta]", loaded.ImportNamesByRelPath)
	}
	restoredRoots := RestoreGoSemanticRoots(repoRoot, loaded.GoSemanticRootsByRel)
	if got := restoredRoots[cleanRepoRoot(repoRoot)].ImportPath; got != "example.com/app" {
		t.Fatalf("restored ImportPath = %q, want example.com/app", got)
	}

	// Reject mismatched commit, parser version, or go.mod digest.
	if _, ok := LoadForDelta(cacheDir, repoRoot, digest, "parser-v1", "commit-other"); ok {
		t.Fatal("LoadForDelta(mismatched commit) = true, want false")
	}
	if _, ok := LoadForDelta(cacheDir, repoRoot, digest, "parser-v2", "commit-a"); ok {
		t.Fatal("LoadForDelta(mismatched parser) = true, want false")
	}
	if _, ok := LoadForDelta(cacheDir, repoRoot, "other-digest", "parser-v1", "commit-a"); ok {
		t.Fatal("LoadForDelta(mismatched go.mod) = true, want false")
	}
}

func TestDiffFilesAndIncrementalImportNamesParity(t *testing.T) {
	t.Parallel()

	repoRoot := t.TempDir()
	fileA := filepath.Join(repoRoot, "a.py")
	fileB := filepath.Join(repoRoot, "b.py")
	if err := os.WriteFile(fileA, []byte("def alpha():\n    return 1\n"), 0o600); err != nil {
		t.Fatalf("write a.py: %v", err)
	}
	if err := os.WriteFile(fileB, []byte("def beta():\n    return 2\n"), 0o600); err != nil {
		t.Fatalf("write b.py: %v", err)
	}

	changed, deleted, stats, ok := DiffFiles(repoRoot, map[string]FileStat{}, []string{fileA, fileB})
	if !ok || len(changed) != 2 || len(deleted) != 0 {
		t.Fatalf("initial DiffFiles = (%v, %v, %v)", changed, deleted, ok)
	}
	byRel := make(map[string][]string)
	UpdateImportNames(repoRoot, byRel, []string{fileA, fileB}, nil, map[string][]string{
		"alpha": {fileA},
		"beta":  {fileB},
	})

	// Modify only fileA and delete fileB.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(fileA, []byte("def alpha_v2():\n    return 3\n"), 0o600); err != nil {
		t.Fatalf("rewrite a.py: %v", err)
	}
	if err := os.Chtimes(fileA, future, future); err != nil {
		t.Fatalf("chtimes a.py: %v", err)
	}
	changed2, deleted2, _, ok := DiffFiles(repoRoot, stats, []string{fileA})
	if !ok || !reflect.DeepEqual(changed2, []string{fileA}) || !reflect.DeepEqual(deleted2, []string{"b.py"}) {
		t.Fatalf("second DiffFiles = (changed=%v, deleted=%v, ok=%v)", changed2, deleted2, ok)
	}

	UpdateImportNames(repoRoot, byRel, changed2, deleted2, map[string][]string{
		"alpha_v2": {fileA},
	})
	got := BuildImportsMap(repoRoot, byRel)
	want := map[string][]string{
		"alpha_v2": {cleanRepoRoot(fileA)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("BuildImportsMap = %v, want %v", got, want)
	}
}
