// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gotypes

import (
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

func TestRunThroughSymlinkedRepoPathPreservesImplementsAndFilePathParity(t *testing.T) {
	t.Parallel()

	realRoot, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/sym\n\ngo 1.26.0\n",
		"main.go": `package main

type Runner interface {
	Run() string
}

type Worker struct{}

func (Worker) Run() string { return helper() }

func helper() string { return "ok" }

func main() {
	var r Runner = Worker{}
	_ = r.Run()
}
`,
	})

	linkParent := t.TempDir()
	linkRoot := filepath.Join(linkParent, "repo-link")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	linkParsed := make([]map[string]any, 0, len(parsedFiles))
	for _, p := range parsedFiles {
		copyMap := map[string]any{}
		for k, v := range p {
			copyMap[k] = v
		}
		rel := relativeSlash(realRoot, exactutil.PayloadString(p, "path"))
		copyMap["path"] = filepath.Join(linkRoot, filepath.FromSlash(rel))
		linkParsed = append(linkParsed, copyMap)
	}
	linkGoFiles := make([]string, 0, len(goFiles))
	for _, f := range goFiles {
		rel := relativeSlash(realRoot, f)
		linkGoFiles = append(linkGoFiles, filepath.Join(linkRoot, filepath.FromSlash(rel)))
	}

	res := Run(Input{
		RepoPath:    linkRoot,
		GoFiles:     linkGoFiles,
		ParsedFiles: linkParsed,
	})
	if res.Implements != 1 {
		t.Fatalf("Implements = %d, want 1 through symlinked repoPath", res.Implements)
	}
	mainParsed := exactutil.IndexByRelativePath(linkRoot, linkParsed)["main.go"]
	if mainParsed == nil {
		t.Fatal("missing main.go in parsed files")
	}
	wantPath := filepath.Join(linkRoot, "main.go")
	edges := exactutil.Edges(mainParsed)
	if len(edges) == 0 {
		t.Fatal("expected emitted go/types edges")
	}
	for _, edge := range edges {
		cf := exactutil.PayloadString(edge, "caller_file")
		tf := exactutil.PayloadString(edge, "callee_file")
		if cf != wantPath || tf != wantPath {
			t.Fatalf("caller_file=%q callee_file=%q, want both %q", cf, tf, wantPath)
		}
	}
}

func TestASTFallbackRejectsCompositeTypeMismatches(t *testing.T) {
	t.Parallel()

	repo, parsedFiles, goFiles := writeRepo(t, map[string]string{
		"go.mod": "module example.com/comp\n\ngo 1.26.0\n",
		"a.go": `package comp

type ByteReader interface {
	Read(p []byte) (int, error)
}

type GoodReader struct{}
func (GoodReader) Read(p []byte) (int, error) { return 0, nil }

type ZeroArgReader struct{}
func (ZeroArgReader) Read() (int, error) { return 0, nil }

type MapReader struct{}
func (MapReader) Read(m map[string]int) (int, error) { return 0, nil }
`,
	})

	parsedByRelMap := exactutil.IndexByRelativePath(repo, parsedFiles)
	fset := token.NewFileSet()
	files := loadFiles(repo, goFiles, parsedByRelMap, fset)
	applier := &implApplier{
		repoPath:      canonicalDir(repo),
		fset:          fset,
		parsedByRel:   parsedByRelMap,
		applied:       map[string]bool{},
		cleanPackages: map[string]bool{},
	}
	emitASTImplementsFallback(fset, files, applier)

	parsed := parsedByRelMap["a.go"]
	if got := exactutil.StringList(exactutil.FindByNameLine(parsed, "structs", "GoodReader", 7)["implemented_interfaces"]); !slices.Equal(got, []string{"ByteReader"}) {
		t.Fatalf("GoodReader implemented_interfaces = %v, want [ByteReader]", got)
	}
	if got := exactutil.StringList(exactutil.FindByNameLine(parsed, "structs", "ZeroArgReader", 10)["implemented_interfaces"]); len(got) != 0 {
		t.Fatalf("ZeroArgReader falsely matched ByteReader: %v", got)
	}
	if got := exactutil.StringList(exactutil.FindByNameLine(parsed, "structs", "MapReader", 13)["implemented_interfaces"]); len(got) != 0 {
		t.Fatalf("MapReader falsely matched ByteReader: %v", got)
	}
}
