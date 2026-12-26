// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/content"
	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/facts/code"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

func TestValueFlowSnapshotBuildersAndStreamEmission(t *testing.T) {
	t.Parallel()

	repoPath := "/tmp/repo"
	repoID := "repository:r_12345678"
	parsedFiles := []map[string]any{
		{
			"path": "/tmp/repo/app.go",
			"lang": "go",
			"taint_findings": []map[string]any{
				{
					"function":     "Handle",
					"kind":         "sql_injection",
					"sink_kind":    "db_query",
					"source_kind":  "http_param",
					"binding":      "q",
					"source_line":  10,
					"sink_line":    15,
					"confidence":   0.9,
					"sink_label":   "sql.Query",
					"source_label": "r.URL.Query",
				},
			},
			"interproc_findings": []map[string]any{
				{
					"source_function_id": "app.go::Handle",
					"sink_function_id":   "app.go::ExecSQL",
					"sink_kind":          "db_query",
					"source_kind":        "http_param",
					"confidence":         0.85,
					"cloud":              false,
					"why_trail": []map[string]any{
						{"function_id": "app.go::Handle", "line": 12, "note": "calls ExecSQL"},
					},
				},
			},
			"dataflow_summaries": []map[string]any{
				{
					"function_id":   "app.go::Handle",
					"function_name": "Handle",
					"language":      "go",
					"effects":       []any{map[string]any{"kind": "param_to_return", "from": 0}},
				},
			},
			"dataflow_sources": []map[string]any{
				{
					"function_id": "app.go::Handle",
					"language":    "go",
					"param_index": 0,
					"source_kind": "http_param",
				},
			},
			"dataflow_functions": []map[string]any{
				{
					"function_id":   "app.go::Handle",
					"function_name": "Handle",
					"language":      "go",
					"start_line":    10,
					"end_line":      20,
					"cfg_blocks": []any{
						map[string]any{"id": 0, "successors": []any{1}},
						map[string]any{"id": 1, "successors": []any{}},
					},
					"reaching_defs": []any{
						map[string]any{"var": "q", "def_line": 10},
					},
					"control_deps": []any{
						map[string]any{"block": 1, "predicate": 0},
					},
				},
			},
		},
	}

	entityRecords := []content.EntityRecord{
		{EntityID: "fn-handle", Path: "app.go", EntityType: "Function", EntityName: "Handle", StartLine: 10, EndLine: 20, Language: "go"},
		{EntityID: "fn-exec", Path: "app.go", EntityType: "Function", EntityName: "ExecSQL", StartLine: 22, EndLine: 30, Language: "go"},
	}
	entities := []model.ContentEntitySnapshot{
		{EntityID: "fn-handle", RelativePath: "app.go", EntityType: "Function", EntityName: "Handle", StartLine: 10, EndLine: 20, Language: "go"},
		{EntityID: "fn-exec", RelativePath: "app.go", EntityType: "Function", EntityName: "ExecSQL", StartLine: 22, EndLine: 30, Language: "go"},
	}

	resolver := newFunctionUIDResolver(entityRecords)
	lookup := buildEntityUIDLookup(entityRecords)
	taint := buildTaintEvidence(repoPath, parsedFiles, lookup)
	interproc := buildInterprocTaintEvidence(repoPath, parsedFiles, resolver)
	summaries := buildFunctionSummaries(repoPath, parsedFiles, resolver)
	sources := buildFunctionSources(parsedFiles)
	dfFuncs := buildDataflowFunctions(repoPath, parsedFiles, lookup)

	snap := RepositorySnapshot{
		RepoPath:                repoPath,
		RemoteURL:               "https://github.com/acme/app",
		FileCount:               1,
		HeadCommitSHA:           "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ContentFiles:            []model.ContentFileSnapshot{{RelativePath: "app.go", Body: "package app\n", Digest: "d1", Language: "go"}},
		ContentEntities:         entities,
		TaintEvidence:           taint,
		InterprocTaintEvidence:  interproc,
		FunctionSummaries:       summaries,
		FunctionSources:         sources,
		DataflowFunctions:       dfFuncs,
		DataflowCatalogVersions: []DataflowCatalogVersionSnapshot{{Language: "go", Catalog: "sinks", Version: "v1"}},
		DataflowScanned:         true,
	}

	if hint := SnapshotFreshnessHint(snap); hint == "" {
		t.Fatal("SnapshotFreshnessHint returned empty")
	}

	repoMeta := repositoryidentity.Metadata{ID: repoID, Name: "app", RemoteURL: "https://github.com/acme/app"}
	var emitted []facts.Envelope
	_, err := StreamFacts(
		context.Background(),
		repoPath,
		repoMeta,
		"run-1",
		"scope:app",
		"gen-1",
		time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		snap,
		false,
		"",
		nil,
		func(env facts.Envelope) error {
			emitted = append(emitted, env)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamFacts failed: %v", err)
	}
	kinds := map[string]int{}
	for _, env := range emitted {
		kinds[env.FactKind]++
	}
	if kinds[code.DataflowScannedFactKind] != 1 {
		t.Errorf("code_dataflow_scanned count = %d, want 1", kinds[code.DataflowScannedFactKind])
	}
	if kinds[code.TaintEvidenceFactKind] == 0 && kinds[code.DataflowFunctionFactKind] == 0 {
		t.Errorf("expected value-flow facts emitted, got kinds=%v", kinds)
	}
}
