// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scipprebuilt

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

// F2: a symlinked .eshu directory must not smuggle outside artifacts in.
func TestDiscoverSymlinkedEshuDirEscapes(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	outside := t.TempDir()
	writeIndex(t, outside, "index.scip", fixtureIndex())
	if err := os.Symlink(outside, filepath.Join(repo, ".eshu")); err != nil {
		t.Fatal(err)
	}
	artifacts, skips := Discover(repo, nil)
	for _, artifact := range artifacts {
		t.Fatalf("escaped artifact discovered: %+v", artifact)
	}
	found := false
	for _, skip := range skips {
		if skip.Reason == ReasonSymlinkEscaped && filepath.Base(skip.Path) == "index.scip" {
			found = true
		}
	}
	if !found {
		t.Fatalf("skips = %v, want symlink_escaped for index.scip", skips)
	}
}

const (
	symDogField = "scip-go gopath example.com/x 1.0 `example.com/x`.Dog#Name."
	symLibHello = "scip-go gopath example.com/x 1.0 `example.com/x/lib`.hello()."
)

// F4: a struct field definition must not overwrite the struct's symbol,
// and a local variable definition must not bind as the caller.
func TestIngestStructFieldAndLocalDefinitions(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	def := int32(scippb.SymbolRole_Definition)
	index := &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "main.go",
		Language:     "go",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symHello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
			{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
			{Symbol: symDog, Kind: scippb.SymbolInformation_Class, DisplayName: "Dog"},
			{Symbol: symDogField, Kind: scippb.SymbolInformation_Property, DisplayName: "Name"},
		},
		Occurrences: []*scippb.Occurrence{
			{Symbol: symDog, SymbolRoles: def, Range: []int32{0, 5, 8}},
			// Field definition inside Dog's span (lines 1-3 1-based).
			{Symbol: symDogField, SymbolRoles: def, Range: []int32{1, 1, 5}},
			{Symbol: symHello, SymbolRoles: def, Range: []int32{3, 5, 10}, EnclosingRange: []int32{3, 0, 3, 30}},
			{Symbol: symMain, SymbolRoles: def, Range: []int32{5, 5, 9}, EnclosingRange: []int32{5, 0, 8, 1}},
			// Local variable defined inside main, enclosing the call site.
			{Symbol: "local 0", SymbolRoles: def, Range: []int32{6, 1, 2}, EnclosingRange: []int32{6, 0, 7, 20}},
			{Symbol: "", SymbolRoles: def, Range: []int32{6, 3, 4}, EnclosingRange: []int32{6, 0, 7, 20}},
			{Symbol: symHello, Range: []int32{7, 6, 11}},
		},
	}}}
	path := writeIndex(t, repo, "index.scip", index)
	parsed := []map[string]any{{
		"path": filepath.Join(repo, "main.go"), "lang": "go",
		"structs": []map[string]any{{"name": "Dog", "line_number": 1, "end_line": 3}},
		"functions": []map[string]any{
			{"name": "hello", "line_number": 4, "end_line": 4},
			{"name": "main", "line_number": 6, "end_line": 9},
		},
	}}
	result := Ingest(repo, []Artifact{{Path: path, Source: SourceRepoLocal}}, parsed, map[string]int{"main.go": 9})
	if len(result.Skips) != 0 {
		t.Fatalf("skips = %+v", result.Skips)
	}
	dog := exactutil.FindByNameLine(parsed[0], "structs", "Dog", 1)
	if got := exactutil.PayloadString(dog, "scip_symbol"); got != symDog {
		t.Fatalf("Dog scip_symbol = %q, want struct symbol %q (field must not overwrite)", got, symDog)
	}
	edges := exactutil.Edges(parsed[0])
	if len(edges) != 1 {
		t.Fatalf("edges = %v, want exactly the main->hello call", edges)
	}
	edge := edges[0]
	if got := exactutil.PayloadString(edge, "caller_symbol"); got != symMain {
		t.Fatalf("caller_symbol = %q, want main %q (local 0 must not bind)", got, symMain)
	}
	if got := exactutil.PayloadInt(edge, "caller_line"); got != 6 {
		t.Fatalf("caller_line = %d, want main entity start line 6", got)
	}
}

// F9: on a delta sync, definitions in unchanged files validate into the
// symbol table and CoveredFiles, while only parsed files are mutated.
func TestIngestWithRepoFilesDeltaParity(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	// Unchanged file exists only on disk (10 lines).
	libBody := "package lib\n\nfunc hello() string { return \"hi\" }\n\n\n\n\n\n\n\n"
	if err := os.MkdirAll(filepath.Join(repo, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "lib", "lib.go"), []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	def := int32(scippb.SymbolRole_Definition)
	index := &scippb.Index{Documents: []*scippb.Document{
		{
			RelativePath: "lib/lib.go", Language: "go",
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symLibHello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
			},
			Occurrences: []*scippb.Occurrence{
				{Symbol: symLibHello, SymbolRoles: def, Range: []int32{2, 5, 10}},
			},
		},
		{
			RelativePath: "main.go", Language: "go",
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
			},
			Occurrences: []*scippb.Occurrence{
				{Symbol: symMain, SymbolRoles: def, Range: []int32{0, 5, 9}, EnclosingRange: []int32{0, 0, 2, 1}},
				{Symbol: symLibHello, Range: []int32{1, 6, 11}},
			},
		},
	}}
	path := writeIndex(t, repo, "index.scip", index)
	parsed := []map[string]any{{
		"path": filepath.Join(repo, "main.go"), "lang": "go",
		"functions": []map[string]any{{"name": "main", "line_number": 1, "end_line": 3}},
	}}
	result := IngestWithRepoFiles(repo, []Artifact{{Path: path, Source: SourceRepoLocal}}, parsed,
		map[string]int{"main.go": 3}, []string{"main.go", "lib/lib.go"})
	if len(result.Skips) != 0 {
		t.Fatalf("skips = %+v, want delta artifact ingested", result.Skips)
	}
	if !result.CoveredFiles["lib/lib.go"] || !result.CoveredFiles["main.go"] {
		t.Fatalf("covered = %v, want unchanged lib and changed main", result.CoveredFiles)
	}
	edges := exactutil.Edges(parsed[0])
	if len(edges) != 1 {
		t.Fatalf("edges = %v, want cross-file edge to unchanged callee", edges)
	}
	edge := edges[0]
	if got := exactutil.PayloadString(edge, "callee_name"); got != "hello" {
		t.Fatalf("callee_name = %q, want hello", got)
	}
	if got := exactutil.PayloadString(edge, "callee_file"); got != filepath.Join(repo, "lib", "lib.go") {
		t.Fatalf("callee_file = %q, want lib/lib.go", got)
	}
	if got := exactutil.PayloadInt(edge, "callee_line"); got != 3 {
		t.Fatalf("callee_line = %d, want 3", got)
	}
	// Only the parsed delta file may be mutated/stamped.
	main := exactutil.FindByNameLine(parsed[0], "functions", "main", 1)
	if main["exact_resolution_covered"] != true {
		t.Fatalf("main stamps = %v", main)
	}
}

func TestDigestsStreamingAndSynthetic(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	regular := filepath.Join(dir, "a.scip")
	if err := os.WriteFile(regular, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	wantRegular := fmt.Sprintf("%x", sha256.Sum256([]byte("payload")))
	missing := filepath.Join(dir, "missing.scip")
	oversize := filepath.Join(dir, "big.scip")
	f, err := os.Create(oversize)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxSCIPArtifactBytes + 7); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	asDir := filepath.Join(dir, "dir.scip")
	if err := os.MkdirAll(asDir, 0o755); err != nil {
		t.Fatal(err)
	}
	digests := Digests([]Artifact{{Path: regular}, {Path: missing}, {Path: oversize}, {Path: asDir}})
	if len(digests) != 4 {
		t.Fatalf("digests = %v, want 4", digests)
	}
	found := map[string]bool{}
	for _, d := range digests {
		found[d] = true
	}
	if !found[wantRegular] || !found[missingDigest(missing)] || !found[oversizeDigest(oversize, MaxSCIPArtifactBytes+7)] {
		t.Fatalf("digests = %v, want streamed + synthetic entries", digests)
	}
	// Change detection: a changed regular artifact changes its digest.
	if err := os.WriteFile(regular, []byte("payload-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := artifactDigest(regular); got == wantRegular {
		t.Fatal("changed artifact must change digest")
	}
}

func TestNameFromSymbolAndNormalizeAndEnclosing(t *testing.T) {
	t.Parallel()
	for symbol, want := range map[string]string{
		"pkg/path#hello().": "hello", "pkg/path#Dog#": "Dog", "": "", "plain": "plain",
	} {
		if got := NameFromSymbol(symbol); got != want {
			t.Fatalf("NameFromSymbol(%q) = %q want %q", symbol, got, want)
		}
	}
	for in, want := range map[string]string{
		"./a/b.go": "a/b.go", "a/../c.go": "c.go", " main.go ": "main.go", "/abs.go": "abs.go",
	} {
		if got := normalizeDocPath(in); got != want {
			t.Fatalf("normalizeDocPath(%q) = %q want %q", in, got, want)
		}
	}
	defs := []*scippb.Occurrence{
		{Symbol: "outer", Range: []int32{0, 0, 1}, EnclosingRange: []int32{0, 0, 9, 0}},
		{Symbol: "inner", Range: []int32{2, 0, 1}, EnclosingRange: []int32{2, 0, 4, 0}},
		{Symbol: "plain", Range: []int32{6, 0, 1}},
	}
	if symbol, line := enclosingDefinition(3, defs); symbol != "inner" || line != 3 {
		t.Fatalf("enclosing(3) = %q,%d want inner,3", symbol, line)
	}
	if symbol, _ := enclosingDefinition(8, defs); symbol != "outer" {
		t.Fatalf("enclosing(8) = %q want outer", symbol)
	}
	if symbol, line := enclosingDefinition(7, defs[2:]); symbol != "plain" || line != 7 {
		t.Fatalf("enclosing fallback = %q,%d want plain,7", symbol, line)
	}
	if symbol, line := enclosingDefinition(1, nil); symbol != "" || line != -1 {
		t.Fatalf("enclosing empty = %q,%d", symbol, line)
	}
	if got := occurrenceLine(&scippb.Occurrence{}); got != 0 {
		t.Fatalf("occurrenceLine empty = %d want 0", got)
	}
	if !pathInside("/repo", "/repo") || !pathInside("/repo", "/repo/a") || pathInside("/repo", "/repo2") || pathInside("/repo", "/etc") {
		t.Fatal("pathInside matrix failed")
	}
}

// F11: a non-regular configured artifact is skipped, never opened.
func TestDiscoverConfiguredNonRegularSkipped(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	dirAsArtifact := filepath.Join(repo, "dir.scip")
	if err := os.MkdirAll(dirAsArtifact, 0o755); err != nil {
		t.Fatal(err)
	}
	artifacts, skips := Discover(repo, []string{dirAsArtifact})
	if len(artifacts) != 0 {
		t.Fatalf("artifacts = %v, want none for a directory", artifacts)
	}
	found := false
	for _, skip := range skips {
		if skip.Path == dirAsArtifact && skip.Reason == ReasonReadError {
			found = true
		}
	}
	if !found {
		t.Fatalf("skips = %v, want read_error for directory artifact", skips)
	}
}
