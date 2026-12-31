// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package exactutil

import (
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
)

// TestEntityBucketsMaterializedByShapeAndStamped verifies that EntityBuckets is
// non-empty, unique, covers the core buckets queried by exact passes, is
// accepted by shape.Materialize end-to-end (an independent path over
// contentEntityBuckets), and is walked completely by Entities and StampCovered.
func TestEntityBucketsMaterializedByShapeAndStamped(t *testing.T) {
	t.Parallel()

	if len(EntityBuckets) == 0 {
		t.Fatal("EntityBuckets is empty")
	}

	seen := make(map[string]struct{}, len(EntityBuckets))
	shapeBuckets := make(map[string][]shape.Entity, len(EntityBuckets))
	parsed := make(map[string]any, len(EntityBuckets))
	for i, bucket := range EntityBuckets {
		if bucket == "" {
			t.Fatal("EntityBuckets contains an empty bucket name")
		}
		if _, dup := seen[bucket]; dup {
			t.Fatalf("EntityBuckets contains duplicate bucket %q", bucket)
		}
		seen[bucket] = struct{}{}
		line := i + 1
		shapeBuckets[bucket] = []shape.Entity{{
			Name:       bucket,
			LineNumber: line,
			EndLine:    line,
		}}
		parsed[bucket] = []map[string]any{{
			"name":        bucket,
			"line_number": line,
			"end_line":    line,
		}}
	}

	// Core code-entity buckets directly queried by gotypes/scipprebuilt.
	for _, core := range []string{
		"functions", "classes", "modules", "variables",
		"structs", "interfaces", "type_aliases", "dockerfile_installs",
	} {
		if _, ok := seen[core]; !ok {
			t.Fatalf("EntityBuckets missing core bucket %q", core)
		}
	}

	mat, err := shape.Materialize(shape.Input{
		RepoID: "repo:test",
		Files: []shape.File{{
			Path:          "sample.go",
			EntityBuckets: shapeBuckets,
		}},
	})
	if err != nil {
		t.Fatalf("shape.Materialize() error = %v", err)
	}
	if len(mat.Entities) != len(EntityBuckets) {
		t.Fatalf("shape.Materialize() produced %d entities, want %d (one per EntityBuckets entry)", len(mat.Entities), len(EntityBuckets))
	}
	materializedNames := make([]string, len(mat.Entities))
	for i, ent := range mat.Entities {
		materializedNames[i] = ent.EntityName
	}
	if !slices.Equal(materializedNames, EntityBuckets) {
		t.Fatalf("materialized entity names = %v, want %v", materializedNames, EntityBuckets)
	}

	StampCovered(parsed, "scip")
	refs := Entities(parsed)
	if len(refs) != len(EntityBuckets) {
		t.Fatalf("Entities() returned %d refs, want %d", len(refs), len(EntityBuckets))
	}
	for _, ref := range refs {
		if ref.Item["exact_resolution_covered"] != true || PayloadString(ref.Item, "exact_resolution_source") != "scip" {
			t.Fatalf("bucket %q entity was not stamped by StampCovered: %v", ref.Bucket, ref.Item)
		}
	}
}

func TestAppendEdgeDedupKeepsFirstResolutionMethod(t *testing.T) {
	t.Parallel()
	parsed := map[string]any{}
	scipEdge := map[string]any{
		"caller_file": "/repo/a.go", "caller_line": 3,
		"callee_file": "/repo/a.go", "callee_line": 1,
		"callee_name": "hello", "ref_line": 4,
		"relationship_type": "CALLS", "resolution_method": "scip",
	}
	if !AppendEdge(parsed, scipEdge) {
		t.Fatal("first edge not appended")
	}
	compilerEdge := map[string]any{
		"caller_file": "/repo/a.go", "caller_line": 3,
		"callee_file": "/repo/a.go", "callee_line": 1,
		"callee_name": "hello", "ref_line": 4,
		"relationship_type": "CALLS", "resolution_method": "compiler_type_check",
	}
	if AppendEdge(parsed, compilerEdge) {
		t.Fatal("duplicate compiler_type_check edge appended over scip edge")
	}
	refEdge := map[string]any{
		"caller_file": "/repo/a.go", "caller_line": 3,
		"callee_file": "/repo/a.go", "callee_line": 1,
		"callee_name": "hello", "ref_line": 4,
		"relationship_type": "REFERENCES", "resolution_method": "compiler_type_check",
	}
	if !AppendEdge(parsed, refEdge) {
		t.Fatal("REFERENCES edge on same line must not collide with CALLS")
	}
	if got := len(Edges(parsed)); got != 2 {
		t.Fatalf("edges = %d, want 2", got)
	}
}

func TestStampCoveredMergesSources(t *testing.T) {
	t.Parallel()
	parsed := map[string]any{
		"functions": []map[string]any{{"name": "f", "line_number": 1, "end_line": 2}},
	}
	StampCovered(parsed, "scip")
	StampCovered(parsed, "go_types")
	item := BucketItems(parsed, "functions")[0]
	if item["exact_resolution_covered"] != true {
		t.Fatalf("covered = %v, want true", item["exact_resolution_covered"])
	}
	if got := PayloadString(item, "exact_resolution_source"); got != "scip+go_types" {
		t.Fatalf("source = %q, want scip+go_types", got)
	}
	StampCovered(parsed, "scip")
	if got := PayloadString(item, "exact_resolution_source"); got != "scip+go_types" {
		t.Fatalf("source after re-stamp = %q, want scip+go_types", got)
	}
}

// F14: PayloadString must skip empty/whitespace/non-string values.
func TestPayloadStringFirstNonEmpty(t *testing.T) {
	t.Parallel()
	payload := map[string]any{"a": "", "b": "   ", "c": 42, "d": " value ", "e": "later"}
	if got := PayloadString(payload, "a", "b", "c", "d", "e"); got != "value" {
		t.Fatalf("PayloadString = %q, want first non-empty %q", got, "value")
	}
	if got := PayloadString(payload, "a", "missing"); got != "" {
		t.Fatalf("PayloadString all-empty = %q, want empty", got)
	}
	if got := PayloadString(payload); got != "" {
		t.Fatalf("PayloadString no keys = %q, want empty", got)
	}
}

func TestPayloadIntShapes(t *testing.T) {
	t.Parallel()
	for value, want := range map[any]int{7: 7, int32(-2): -2, int64(9): 9, 3.9: 3, "x": 0, nil: 0} {
		if got := PayloadInt(map[string]any{"k": value}, "k"); got != want {
			t.Fatalf("PayloadInt(%#v) = %d, want %d", value, got, want)
		}
	}
	if got := PayloadInt(map[string]any{}, "missing"); got != 0 {
		t.Fatalf("PayloadInt missing = %d, want 0", got)
	}
}

func TestRelativeAndAbsolutePathAndIndex(t *testing.T) {
	t.Parallel()
	repo := "/repo"
	byRelKey := map[string]any{"relative_path": "sub/../a.go", "path": "ignored"}
	if got := RelativePath(repo, byRelKey); got != "a.go" {
		t.Fatalf("RelativePath = %q, want a.go", got)
	}
	byPath := map[string]any{"path": "/repo/pkg/b.go"}
	if got := RelativePath(repo, byPath); got != "pkg/b.go" {
		t.Fatalf("RelativePath from path = %q, want pkg/b.go", got)
	}
	if got := RelativePath(repo, map[string]any{}); got != "" {
		t.Fatalf("RelativePath empty = %q", got)
	}
	if got := AbsolutePath(repo, byPath); got != "/repo/pkg/b.go" {
		t.Fatalf("AbsolutePath = %q", got)
	}
	if got := AbsolutePath(repo, map[string]any{"relative_path": "c/d.go"}); got != "/repo/c/d.go" {
		t.Fatalf("AbsolutePath from rel = %q, want /repo/c/d.go", got)
	}
	if got := AbsolutePath(repo, map[string]any{}); got != "" {
		t.Fatalf("AbsolutePath empty = %q", got)
	}
	index := IndexByRelativePath(repo, []map[string]any{byPath, {}, {"relative_path": "x.go"}})
	if len(index) != 2 || index["pkg/b.go"] == nil || index["x.go"] == nil {
		t.Fatalf("IndexByRelativePath = %v", index)
	}
}

func TestEntitiesBucketsAndSpans(t *testing.T) {
	t.Parallel()
	parsed := map[string]any{
		"functions": []map[string]any{
			{"name": "outer", "line_number": 1, "end_line": 20},
			{"name": "inner", "line_number": 5, "end_line": 8},
		},
		"structs": []map[string]any{
			{"name": "Thing", "line_number": 5, "end_line": 12},
		},
		"variables": []map[string]any{
			{"name": "v", "line_number": 6},
		},
	}
	if got := len(Entities(parsed)); got != 4 {
		t.Fatalf("Entities = %d, want 4", got)
	}
	if got := len(BucketItems(parsed, "functions")); got != 2 {
		t.Fatalf("BucketItems = %d, want 2", got)
	}
	if got := BucketItems(parsed, "missing_bucket"); got != nil {
		t.Fatalf("BucketItems missing = %v, want nil", got)
	}
	if start, end := EntitySpan(map[string]any{"line_number": 6}); start != 6 || end != 6 {
		t.Fatalf("EntitySpan no-end = %d,%d want 6,6", start, end)
	}
	if start, end := EntitySpan(map[string]any{"line_number": 9, "end_line": 2}); start != 9 || end != 9 {
		t.Fatalf("EntitySpan inverted = %d,%d want 9,9", start, end)
	}
	// Exact start-line wins, smallest span among exact matches.
	bucket, item := FindEnclosing(parsed, 5, nil)
	if bucket != "functions" || PayloadString(item, "name") != "inner" {
		t.Fatalf("FindEnclosing exact = %s/%v, want functions/inner", bucket, item)
	}
	bucket, item = FindEnclosing(parsed, 6, nil)
	if PayloadString(item, "name") != "v" || bucket != "variables" {
		t.Fatalf("FindEnclosing smallest = %s/%v, want variables/v", bucket, item)
	}
	if _, item := FindEnclosing(parsed, 99, nil); item != nil {
		t.Fatalf("FindEnclosing outside = %v, want nil", item)
	}
	if _, item := FindEnclosing(parsed, 6, []string{"structs"}); PayloadString(item, "name") != "Thing" {
		t.Fatalf("FindEnclosing bucket-filtered = %v, want Thing", item)
	}
	if got := FindByNameLine(parsed, "functions", "inner", 7); got == nil {
		t.Fatal("FindByNameLine enclosing line must match")
	}
	if got := FindByNameLine(parsed, "functions", "inner", 0); got == nil {
		t.Fatal("FindByNameLine any-line must match")
	}
	if got := FindByNameLine(parsed, "functions", "absent", 0); got != nil {
		t.Fatalf("FindByNameLine absent = %v, want nil", got)
	}
}

func TestSortedUniqueSetAndRemove(t *testing.T) {
	t.Parallel()
	got := SortedUnique([]string{" b ", "a", "", "a", "  ", "c"})
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("SortedUnique = %v", got)
	}
	item := map[string]any{}
	SetStringList(item, "k", []string{"z", "y", "y"})
	if list := StringList(item["k"]); len(list) != 2 || list[0] != "y" {
		t.Fatalf("SetStringList = %v", list)
	}
	SetStringList(item, "k", nil)
	if _, ok := item["k"]; ok {
		t.Fatalf("SetStringList empty must delete key: %v", item)
	}
	if got := StringList(" solo "); len(got) != 1 {
		t.Fatalf("StringList bare string = %v", got)
	}
	if got := StringList("   "); got != nil {
		t.Fatalf("StringList blank = %v, want nil", got)
	}
	if got := StringList(123); got != nil {
		t.Fatalf("StringList other = %v, want nil", got)
	}
	if got := StringList([]any{"a", 1, "b"}); len(got) != 2 {
		t.Fatalf("StringList mixed any = %v", got)
	}
	src := []string{"a"}
	copied := StringList(src)
	copied[0] = "mutated"
	if src[0] != "a" {
		t.Fatal("StringList must copy []string")
	}
	RemoveString(item, "absent", "x")
	if len(item) != 0 {
		t.Fatalf("RemoveString absent mutated item: %v", item)
	}
}

func TestMergeSourceMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct{ existing, next, want string }{
		{"", "scip", "scip"},
		{"scip", "", "scip"},
		{"scip", "scip", "scip"},
		{"scip", "go_types", "scip+go_types"},
		{"go_types", "scip", "scip+go_types"},
		{"scip+go_types", "scip", "scip+go_types"},
		{"scip+go_types", "go_types", "scip+go_types"},
		{"other", "scip", "other"},
		{"  scip ", " go_types ", "scip+go_types"},
	}
	for _, tc := range cases {
		if got := MergeSource(tc.existing, tc.next); got != tc.want {
			t.Fatalf("MergeSource(%q,%q) = %q want %q", tc.existing, tc.next, got, tc.want)
		}
	}
}

func TestLineCountCases(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]int{
		"": 0, "a": 1, "a\n": 1, "a\nb": 2, "a\nb\n": 2,
		"a\r\nb\r\n": 2, "\n": 1, "\n\n": 2, "a\n\nb\n": 3,
	} {
		if got := LineCount(body); got != want {
			t.Fatalf("LineCount(%q) = %d want %d", body, got, want)
		}
	}
}

func TestEdgeSetSeededAndDedup(t *testing.T) {
	t.Parallel()
	edge := func(callee string, ref int) map[string]any {
		return map[string]any{
			"caller_file": "/r/a.go", "caller_line": 1,
			"callee_file": "/r/b.go", "callee_line": 2,
			"callee_name": callee, "ref_line": ref,
			"relationship_type": "CALLS", "resolution_method": "scip",
		}
	}
	parsed := map[string]any{"function_calls_scip": []map[string]any{edge("seed", 3)}}
	set := NewEdgeSet(parsed)
	if set.Add(edge("seed", 3)) {
		t.Fatal("seeded edge must dedup")
	}
	if !set.Add(edge("next", 4)) || !set.Add(edge("next", 5)) {
		t.Fatal("distinct edges must append")
	}
	if set.Add(edge("next", 4)) {
		t.Fatal("repeat must dedup")
	}
	if got := len(Edges(parsed)); got != 3 {
		t.Fatalf("edges = %d want 3", got)
	}
	var nilSet *EdgeSet
	if nilSet.Add(edge("x", 1)) {
		t.Fatal("nil EdgeSet Add must be false")
	}
	if got := Edges(map[string]any{}); len(got) != 0 {
		t.Fatalf("Edges empty = %v", got)
	}
}

func TestStringListAndAppendUnique(t *testing.T) {
	t.Parallel()
	item := map[string]any{"k": []any{"b", "a"}}
	if !AppendUnique(item, "k", "c", "a") {
		t.Fatal("AppendUnique should report growth")
	}
	got := StringList(item["k"])
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("list = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("list = %v, want %v", got, want)
		}
	}
	if AppendUnique(item, "k", "a") {
		t.Fatal("AppendUnique duplicate should not report growth")
	}
	RemoveString(item, "k", "b")
	if got := StringList(item["k"]); len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("after remove = %v", got)
	}
}
