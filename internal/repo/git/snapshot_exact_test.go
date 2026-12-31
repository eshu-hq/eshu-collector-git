// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"google.golang.org/protobuf/proto"

	"github.com/eshu-hq/eshu-collector-git/internal/content/shape"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/exactutil"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/scipprebuilt"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
)

func exactEntity(entities []model.ContentEntitySnapshot, entityType string, name string) *model.ContentEntitySnapshot {
	for i := range entities {
		if entities[i].EntityType == entityType && entities[i].EntityName == name {
			return &entities[i]
		}
	}
	return nil
}

func metadataStrings(entity *model.ContentEntitySnapshot, key string) []string {
	if entity == nil {
		return nil
	}
	switch typed := entity.Metadata[key].(type) {
	case []string:
		return typed
	case []any:
		out := []string{}
		for _, item := range typed {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	default:
		return nil
	}
}

func containsExact(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestSnapshotGoTypesExactResolution(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "go.mod", "module example.com/exact\n\ngo 1.26.0\n")
	writeFile(t, dir, "main.go", `package main

type Greeter interface {
	Greet() string
}

type English struct{}

func (English) Greet() string { return hello() }

func hello() string { return "hi" }

func main() {
	var g Greeter = English{}
	_ = g.Greet()
}
`)
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "exact fixture")

	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 1}
	snapshot, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{RepoPath: dir})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}
	english := exactEntity(snapshot.ContentEntities, "Struct", "English")
	if english == nil {
		t.Fatalf("English struct entity missing in %+v", snapshot.ContentEntities)
	}
	if english.Metadata["exact_resolution_covered"] != true {
		t.Fatalf("English covered = %v, want true", english.Metadata)
	}
	if got, _ := english.Metadata["exact_resolution_source"].(string); got != "go_types" {
		t.Fatalf("English source = %q, want go_types (%v)", got, english.Metadata)
	}
	if !containsExact(metadataStrings(english, "implemented_interfaces"), "Greeter") {
		t.Fatalf("English implemented_interfaces = %v, want Greeter", english.Metadata)
	}
	if got, _ := english.Metadata["implemented_interfaces_resolution_method"].(string); got != "compiler_type_check" {
		t.Fatalf("implements method = %q, want compiler_type_check", got)
	}
	greet := exactEntity(snapshot.ContentEntities, "Function", "Greet")
	if greet == nil || !containsExact(metadataStrings(greet, "dead_code_root_kinds"), "go.interface_method_implementation") {
		t.Fatalf("Greet entity = %+v, want interface method root", greet)
	}
	foundCompilerCall := false
	for _, fileData := range snapshot.FileData {
		edges, _ := fileData["function_calls_scip"].([]map[string]any)
		for _, edge := range edges {
			if name, _ := edge["callee_name"].(string); name == "hello" {
				if method, _ := edge["resolution_method"].(string); method != "compiler_type_check" {
					t.Fatalf("hello edge resolution_method = %q, want compiler_type_check (%v)", method, edge)
				}
				if rel, _ := edge["relationship_type"].(string); rel == "CALLS" {
					foundCompilerCall = true
				}
			}
			if method, _ := edge["resolution_method"].(string); method == "scip" {
				t.Fatalf("go/types-only snapshot must not emit scip edges: %v", edge)
			}
		}
	}
	if !foundCompilerCall {
		t.Fatal("compiler_type_check CALLS edge to hello missing from parsed file data")
	}
}

func TestSnapshotPrebuiltSCIPExactResolution(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "go.mod", "module example.com/scipx\n\ngo 1.26.0\n")
	mainGo := "package main\n\nfunc hello() string { return \"hi\" }\n\nfunc main() { _ = hello() }\n"
	writeFile(t, dir, "main.go", mainGo)
	def := int32(scippb.SymbolRole_Definition)
	symHello := "scip-go gopath example.com/scipx .hello()."
	symMain := "scip-go gopath example.com/scipx .main()."
	index := &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "main.go", Language: "go",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symHello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
			{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
		},
		Occurrences: []*scippb.Occurrence{
			{Symbol: symHello, SymbolRoles: def, Range: []int32{2, 5, 10}},
			{Symbol: symMain, SymbolRoles: def, Range: []int32{4, 5, 9}, EnclosingRange: []int32{4, 0, 4, 28}},
			{Symbol: symHello, Range: []int32{4, 18, 23}},
		},
	}}}
	body, err := proto.Marshal(index)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.scip"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "scip fixture")

	disabled := false
	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 1, GoTypesEnabled: &disabled}
	snapshot, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{RepoPath: dir})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}
	if len(snapshot.SCIPArtifactDigests) != 1 {
		t.Fatalf("SCIPArtifactDigests = %v, want one digest", snapshot.SCIPArtifactDigests)
	}
	hello := exactEntity(snapshot.ContentEntities, "Function", "hello")
	if hello == nil {
		t.Fatal("hello entity missing")
	}
	if hello.Metadata["exact_resolution_covered"] != true {
		t.Fatalf("hello covered = %v, want true", hello.Metadata)
	}
	if got, _ := hello.Metadata["exact_resolution_source"].(string); got != "scip" {
		t.Fatalf("hello source = %q, want scip (%v)", got, hello.Metadata)
	}
	if got, _ := hello.Metadata["scip_symbol"].(string); got != symHello {
		t.Fatalf("hello scip_symbol = %q, want %q", got, symHello)
	}
	foundSCIPCall := false
	for _, fileData := range snapshot.FileData {
		edges, _ := fileData["function_calls_scip"].([]map[string]any)
		for _, edge := range edges {
			if method, _ := edge["resolution_method"].(string); method == "compiler_type_check" || method == "declared" {
				t.Fatalf("go/types disabled snapshot must not emit compiler_type_check/declared edges: %v", edge)
			}
			if name, _ := edge["callee_name"].(string); name == "hello" &&
				edge["resolution_method"] == "scip" && edge["relationship_type"] == "CALLS" {
				foundSCIPCall = true
			}
		}
	}
	if !foundSCIPCall {
		t.Fatal("scip CALLS edge to hello missing")
	}
	// Freshness must fold the artifact digest: removing it changes the hint.
	withArtifact := snapshotFreshnessHint(snapshot)
	snapshot.SCIPArtifactDigests = nil
	withoutArtifact := snapshotFreshnessHint(snapshot)
	if withArtifact == withoutArtifact {
		t.Fatal("freshness hint must change with .scip artifact digests")
	}
	if !strings.HasPrefix(withArtifact, "snapshot:") {
		t.Fatalf("freshness hint = %q", withArtifact)
	}
}

func sumMetricPoints(t *testing.T, reader *sdkmetric.ManualReader, name string) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	out := map[string]int64{}
	for _, scope := range rm.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name != name {
				continue
			}
			sum, ok := metric.Data.(metricdata.Sum[int64])
			if !ok {
				t.Fatalf("metric %s data = %T, want Sum[int64]", name, metric.Data)
			}
			for _, point := range sum.DataPoints {
				for _, kv := range point.Attributes.ToSlice() {
					out[string(kv.Key)+"="+kv.Value.AsString()] += point.Value
				}
			}
		}
	}
	return out
}

// F13: prebuilt SCIP counters record ingested/skipped/edges with the
// source, reason, and edge_kind attributes.
func TestSnapshotSCIPTelemetryCounters(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "go.mod", "module example.com/scipx\n\ngo 1.26.0\n")
	writeFile(t, dir, "main.go", "package main\n\nfunc hello() string { return \"hi\" }\n\nfunc main() { _ = hello() }\n")
	def := int32(scippb.SymbolRole_Definition)
	symHello := "scip-go gopath example.com/scipx .hello()."
	symMain := "scip-go gopath example.com/scipx .main()."
	index := &scippb.Index{Documents: []*scippb.Document{{
		RelativePath: "main.go", Language: "go",
		Symbols: []*scippb.SymbolInformation{
			{Symbol: symHello, Kind: scippb.SymbolInformation_Function, DisplayName: "hello"},
			{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
		},
		Occurrences: []*scippb.Occurrence{
			{Symbol: symHello, SymbolRoles: def, Range: []int32{2, 5, 10}},
			{Symbol: symMain, SymbolRoles: def, Range: []int32{4, 5, 9}, EnclosingRange: []int32{4, 0, 4, 28}},
			{Symbol: symHello, Range: []int32{4, 18, 23}},
		},
	}}}
	body, err := proto.Marshal(index)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.scip"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "corrupt.scip"), []byte("not protobuf at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "telemetry fixture")

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	instruments, err := telemetry.NewInstruments(provider.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	disabled := false
	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 1, GoTypesEnabled: &disabled, Instruments: instruments}
	if _, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{RepoPath: dir}); err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}
	ingested := sumMetricPoints(t, reader, "eshu_dp_collector_scip_artifacts_ingested_total")
	if got := ingested["source="+scipprebuilt.SourceRepoLocal]; got != 1 {
		t.Fatalf("ingested = %v, want source=repo_local:1", ingested)
	}
	skipped := sumMetricPoints(t, reader, "eshu_dp_collector_scip_artifacts_skipped_total")
	if got := skipped[telemetry.MetricDimensionReason+"="+scipprebuilt.ReasonCorruptProtobuf]; got != 1 {
		t.Fatalf("skipped = %v, want reason=corrupt_protobuf:1", skipped)
	}
	edges := sumMetricPoints(t, reader, "eshu_dp_collector_scip_edges_emitted_total")
	if got := edges[telemetry.MetricDimensionEdgeKind+"="+scipprebuilt.EdgeKindCalls]; got != 1 {
		t.Fatalf("edges = %v, want edge_kind=calls:1", edges)
	}
}

// F9: a delta run parses only the changed file, but SCIP edges to an
// unchanged callee still resolve from the full file list.
func TestRunExactResolutionPassesDeltaSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module example.com/delta\n\ngo 1.26.0\n")
	libBody := "package lib\n\nfunc Hello() string { return \"hi\" }\n"
	writeFile(t, dir, "lib/lib.go", libBody)
	mainBody := "package main\n\nfunc main() { _ = run() }\n\nfunc run() string { return \"x\" }\n"
	writeFile(t, dir, "main.go", mainBody)
	def := int32(scippb.SymbolRole_Definition)
	symHello := "scip-go gopath example.com/delta/lib .Hello()."
	symMain := "scip-go gopath example.com/delta .main()."
	index := &scippb.Index{Documents: []*scippb.Document{
		{
			RelativePath: "lib/lib.go", Language: "go",
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symHello, Kind: scippb.SymbolInformation_Function, DisplayName: "Hello"},
			},
			Occurrences: []*scippb.Occurrence{
				{Symbol: symHello, SymbolRoles: def, Range: []int32{2, 5, 10}},
			},
		},
		{
			RelativePath: "main.go", Language: "go",
			Symbols: []*scippb.SymbolInformation{
				{Symbol: symMain, Kind: scippb.SymbolInformation_Function, DisplayName: "main"},
			},
			Occurrences: []*scippb.Occurrence{
				{Symbol: symMain, SymbolRoles: def, Range: []int32{2, 5, 9}, EnclosingRange: []int32{2, 0, 2, 28}},
				{Symbol: symHello, Range: []int32{2, 18, 23}},
			},
		},
	}}
	body, err := proto.Marshal(index)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.scip"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	// Delta: only main.go was parsed this sync.
	parsed := []map[string]any{{
		"path": filepath.Join(dir, "main.go"), "lang": "go",
		"functions": []map[string]any{
			{"name": "main", "line_number": 3, "end_line": 3},
			{"name": "run", "line_number": 5, "end_line": 5},
		},
	}}
	shapeFiles := []shape.File{{Path: "main.go", Body: mainBody}}
	full := []discovery.FileWithSize{
		{Path: filepath.Join(dir, "main.go")},
		{Path: filepath.Join(dir, "lib", "lib.go")},
	}
	disabled := false
	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 1, GoTypesEnabled: &disabled}
	digests := snapshotter.runExactResolutionPasses(context.Background(), dir, shapeFiles, parsed, full)
	if len(digests) != 1 {
		t.Fatalf("digests = %v, want one", digests)
	}
	edges := exactutil.Edges(parsed[0])
	if len(edges) != 1 {
		t.Fatalf("delta edges = %v, want cross-file edge to unchanged Hello", edges)
	}
	if got := exactutil.PayloadString(edges[0], "callee_name"); got != "Hello" {
		t.Fatalf("callee = %q, want Hello", got)
	}
	if got := exactutil.PayloadString(edges[0], "callee_file"); got != filepath.Join(dir, "lib", "lib.go") {
		t.Fatalf("callee_file = %q, want unchanged lib file", got)
	}
	mainItem := exactutil.FindByNameLine(parsed[0], "functions", "main", 3)
	if mainItem["exact_resolution_covered"] != true {
		t.Fatalf("main stamps = %v, want scip covered", mainItem)
	}
}

func TestPreparseConfigForFoldsExactInputs(t *testing.T) {
	t.Parallel()
	disabled := false
	base := PreparseConfigFor(NativeRepositorySnapshotter{}, PreparseSyncOptions{}, nil, nil)
	if !base.GoTypesEnabled {
		t.Fatal("absent GoTypesEnabled must fold as enabled")
	}
	off := PreparseConfigFor(
		NativeRepositorySnapshotter{GoTypesEnabled: &disabled},
		PreparseSyncOptions{}, nil, nil,
	)
	if off.GoTypesEnabled {
		t.Fatal("explicit false must fold as disabled")
	}
	withDigests := PreparseConfigFor(
		NativeRepositorySnapshotter{
			SCIPArtifactPaths:   []string{"ci/index.scip"},
			SCIPArtifactDigests: []string{"abc123"},
		},
		PreparseSyncOptions{}, nil, nil,
	)
	if len(withDigests.SCIPArtifactDigests) != 1 || len(withDigests.SCIPArtifactPaths) != 1 {
		t.Fatalf("preparse exact config = %+v", withDigests)
	}
}

// TestExactUtilEntityBucketsMatchesSnapshotEntityBuckets guards against drift
// between exactutil.EntityBuckets (derived from content/shape) and the
// collector's independent snapshotEntityBuckets table in either direction.
func TestExactUtilEntityBucketsMatchesSnapshotEntityBuckets(t *testing.T) {
	t.Parallel()

	exactSet := make(map[string]struct{}, len(exactutil.EntityBuckets))
	for _, bucket := range exactutil.EntityBuckets {
		exactSet[bucket] = struct{}{}
	}
	snapSet := make(map[string]struct{}, len(snapshotEntityBuckets))
	for _, mapping := range snapshotEntityBuckets {
		snapSet[mapping.bucket] = struct{}{}
		if _, ok := exactSet[mapping.bucket]; !ok {
			t.Errorf("snapshotEntityBuckets entry %q missing from exactutil.EntityBuckets", mapping.bucket)
		}
	}
	for _, bucket := range exactutil.EntityBuckets {
		if _, ok := snapSet[bucket]; !ok {
			t.Errorf("exactutil.EntityBuckets entry %q missing from snapshotEntityBuckets", bucket)
		}
	}
}
