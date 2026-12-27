// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package scipprebuilt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
)

const (
	symHello = "scip-go gopath example.com/x 1.0 `example.com/x`.hello()."
	symMain  = "scip-go gopath example.com/x 1.0 `example.com/x`.main()."
	symDog   = "scip-go gopath example.com/x 1.0 `example.com/x`.Dog#"
	symPet   = "scip-go gopath example.com/x 1.0 `example.com/x`.Pet#"
	symKind  = "scip-go gopath example.com/x 1.0 `example.com/x`.Kind#"
)

func writeIndex(t *testing.T, dir string, name string, index *scippb.Index) string {
	t.Helper()
	body, err := proto.Marshal(index)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fixtureIndex() *scippb.Index {
	def := int32(scippb.SymbolRole_Definition)
	return &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "main.go",
		Language:     "go",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symHello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
			{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
			{
				Symbol: symDog, Kind: scippb.SymbolInformation_Class, DisplayName: "Dog",
				Relationships: []*scippb.Relationship{{Symbol: symPet, IsImplementation: true}},
			},
			{Symbol: symPet, Kind: scippb.SymbolInformation_Interface, DisplayName: "Pet"},
			{Symbol: symKind, Kind: scippb.SymbolInformation_Type, DisplayName: "Kind"},
		},
		Occurrences: []*scippb.Occurrence{
			{Symbol: symKind, SymbolRoles: def, Range: []int32{0, 5, 9}},
			{Symbol: symDog, SymbolRoles: def, Range: []int32{2, 5, 8}},
			{Symbol: symHello, SymbolRoles: def, Range: []int32{4, 5, 10}, EnclosingRange: []int32{4, 0, 4, 30}},
			{Symbol: symMain, SymbolRoles: def, Range: []int32{6, 5, 9}, EnclosingRange: []int32{6, 0, 8, 1}},
			{Symbol: symHello, Range: []int32{7, 6, 11}},
			{Symbol: symKind, Range: []int32{7, 14, 18}},
		},
	}}}
}

func fixtureParsed(repo string) []map[string]any {
	return []map[string]any{{
		"path": filepath.Join(repo, "main.go"),
		"lang": "go",
		"type_aliases": []map[string]any{
			{"name": "Kind", "line_number": 1, "end_line": 1},
		},
		"structs": []map[string]any{
			{"name": "Dog", "line_number": 3, "end_line": 3},
		},
		"functions": []map[string]any{
			{"name": "hello", "line_number": 5, "end_line": 5},
			{"name": "main", "line_number": 7, "end_line": 9},
		},
	}}
}

func TestIngestValidArtifact(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	path := writeIndex(t, repo, "index.scip", fixtureIndex())
	parsed := fixtureParsed(repo)
	result := Ingest(repo, []Artifact{{Path: path, Source: SourceRepoLocal}}, parsed, map[string]int{"main.go": 9})

	if len(result.Skips) != 0 {
		t.Fatalf("skips = %+v, want none", result.Skips)
	}
	if !result.CoveredFiles["main.go"] || result.IngestedBySource[SourceRepoLocal] != 1 {
		t.Fatalf("covered/ingested = %v/%v", result.CoveredFiles, result.IngestedBySource)
	}
	if len(result.Digests) != 1 || result.Digests[0] == "" {
		t.Fatalf("digests = %v", result.Digests)
	}
	hello := exactutil.FindByNameLine(parsed[0], "functions", "hello", 5)
	if got := exactutil.PayloadString(hello, "scip_symbol"); got != symHello {
		t.Fatalf("scip_symbol = %q, want %q", got, symHello)
	}
	if hello["exact_resolution_covered"] != true ||
		exactutil.PayloadString(hello, "exact_resolution_source") != "scip" {
		t.Fatalf("hello exact stamps = %v", hello)
	}
	dog := exactutil.FindByNameLine(parsed[0], "structs", "Dog", 3)
	if got := exactutil.StringList(dog["implemented_interfaces"]); len(got) != 1 || got[0] != "Pet" {
		t.Fatalf("implemented_interfaces = %v, want [Pet]", got)
	}
	if got := exactutil.PayloadString(dog, "implemented_interfaces_resolution_method"); got != "scip" {
		t.Fatalf("implements method = %q, want scip", got)
	}
	edges := exactutil.Edges(parsed[0])
	if len(edges) != 2 {
		t.Fatalf("edges = %d, want 2: %v", len(edges), edges)
	}
	var calls, refs map[string]any
	for _, edge := range edges {
		if exactutil.PayloadString(edge, "resolution_method") != "scip" {
			t.Fatalf("edge resolution_method = %v, want scip", edge)
		}
		switch exactutil.PayloadString(edge, "relationship_type") {
		case "CALLS":
			calls = edge
		case "REFERENCES":
			refs = edge
		}
	}
	if calls == nil || exactutil.PayloadString(calls, "callee_name") != "hello" ||
		exactutil.PayloadString(calls, "caller_symbol") != symMain ||
		exactutil.PayloadInt(calls, "ref_line") != 8 {
		t.Fatalf("calls edge = %v", calls)
	}
	if refs == nil || exactutil.PayloadString(refs, "callee_name") != "Kind" {
		t.Fatalf("references edge = %v", refs)
	}
	if result.EdgesByKind[EdgeKindCalls] != 1 || result.EdgesByKind[EdgeKindReferences] != 1 ||
		result.EdgesByKind[EdgeKindImplements] != 1 {
		t.Fatalf("edges by kind = %v", result.EdgesByKind)
	}
}

func TestIngestSkips(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()

	corrupt := filepath.Join(repo, "corrupt.scip")
	if err := os.WriteFile(corrupt, []byte("not a protobuf stream at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := writeIndex(t, repo, "empty.scip", &scippb.Index{})
	stale := writeIndex(t, repo, "stale.scip", &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "gone.go",
		Occurrences: []*scippb.Occurrence{
			{Symbol: symHello, SymbolRoles: int32(scippb.SymbolRole_Definition), Range: []int32{0, 0, 5}},
		},
	}}})
	outOfBounds := writeIndex(t, repo, "bounds.scip", &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "main.go",
		Occurrences: []*scippb.Occurrence{
			{Symbol: symHello, SymbolRoles: int32(scippb.SymbolRole_Definition), Range: []int32{500, 0, 5}},
		},
	}}})
	oversize := filepath.Join(repo, "big.scip")
	bigFile, err := os.Create(oversize)
	if err != nil {
		t.Fatal(err)
	}
	if err := bigFile.Truncate(MaxSCIPArtifactBytes + 1); err != nil {
		t.Fatal(err)
	}
	if err := bigFile.Close(); err != nil {
		t.Fatal(err)
	}

	parsed := fixtureParsed(repo)
	result := Ingest(repo, []Artifact{
		{Path: corrupt, Source: SourceRepoLocal},
		{Path: empty, Source: SourceRepoLocal},
		{Path: stale, Source: SourceRepoLocal},
		{Path: outOfBounds, Source: SourceRepoLocal},
		{Path: oversize, Source: SourceRepoLocal},
		{Path: filepath.Join(repo, "missing.scip"), Source: SourceConfigured},
	}, parsed, map[string]int{"main.go": 9})

	reasons := map[string]string{}
	for _, skip := range result.Skips {
		reasons[filepath.Base(skip.Path)] = skip.Reason
	}
	want := map[string]string{
		"corrupt.scip": ReasonCorruptProtobuf,
		"empty.scip":   ReasonEmptyIndex,
		"stale.scip":   ReasonNoMatchingFiles,
		"bounds.scip":  ReasonNoMatchingFiles,
		"big.scip":     ReasonOversize,
		"missing.scip": ReasonReadError,
	}
	for name, reason := range want {
		if reasons[name] != reason {
			t.Fatalf("skip[%s] = %q, want %q (all: %v)", name, reasons[name], reason, reasons)
		}
	}
	if len(result.CoveredFiles) != 0 {
		t.Fatalf("covered = %v, want none", result.CoveredFiles)
	}
	hello := exactutil.FindByNameLine(parsed[0], "functions", "hello", 5)
	if _, stamped := hello["exact_resolution_covered"]; stamped {
		t.Fatal("skipped artifacts must not stamp exact coverage")
	}
}

func TestDiscoverRepoLocalAndConfigured(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	writeIndex(t, repo, "index.scip", fixtureIndex())
	writeIndex(t, repo, ".eshu/extra.scip", fixtureIndex())
	writeIndex(t, repo, ".scip/more.scip", fixtureIndex())
	outside := t.TempDir()
	writeIndex(t, outside, "outside.scip", fixtureIndex())
	if err := os.Symlink(filepath.Join(outside, "outside.scip"), filepath.Join(repo, "escape.scip")); err != nil {
		t.Fatal(err)
	}
	insideTarget := writeIndex(t, repo, "real.scip", fixtureIndex())
	if err := os.Symlink(insideTarget, filepath.Join(repo, "link.scip")); err != nil {
		t.Fatal(err)
	}
	configured := writeIndex(t, outside, "configured.scip", fixtureIndex())

	artifacts, skips := Discover(repo, []string{configured})
	names := map[string]string{}
	for _, artifact := range artifacts {
		names[filepath.Base(artifact.Path)] = artifact.Source
	}
	// link.scip canonicalizes to real.scip, so dedup keeps one of them.
	for _, want := range []string{"index.scip", "extra.scip", "more.scip", "link.scip"} {
		if names[want] != SourceRepoLocal {
			t.Fatalf("artifact %s source = %q, want repo_local (%v)", want, names[want], names)
		}
	}
	if names["configured.scip"] != SourceConfigured {
		t.Fatalf("configured source = %q", names["configured.scip"])
	}
	escaped := false
	for _, skip := range skips {
		if skip.Reason == ReasonSymlinkEscaped && strings.HasSuffix(skip.Path, "escape.scip") {
			escaped = true
		}
	}
	if !escaped {
		t.Fatalf("expected symlink_escaped skip, got %v", skips)
	}
}

func TestDiscoverCapExceeded(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	for i := 0; i < MaxSCIPArtifactsPerRepo+3; i++ {
		name := filepath.Join(repo, "a"+strings.Repeat("x", i)+".scip")
		// Distinct names of increasing length keep sort order stable.
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	artifacts, skips := Discover(repo, nil)
	if len(artifacts) != MaxSCIPArtifactsPerRepo {
		t.Fatalf("artifacts = %d, want %d", len(artifacts), MaxSCIPArtifactsPerRepo)
	}
	capped := 0
	for _, skip := range skips {
		if skip.Reason == ReasonCapExceeded {
			capped++
		}
	}
	if capped != 3 {
		t.Fatalf("cap_exceeded skips = %d, want 3 (%v)", capped, skips)
	}
}
