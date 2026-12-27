// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package shape

import "testing"

// TestMaterializePreservesExactResolutionMetadata proves every metadata
// key the exact-resolution passes stamp on parser entities survives
// content-entity materialization into entity metadata.
func TestMaterializePreservesExactResolutionMetadata(t *testing.T) {
	t.Parallel()
	metadata := map[string]any{
		"exact_resolution_covered":                 true,
		"exact_resolution_source":                  "scip+go_types",
		"scope_exactness_blockers":                 []string{"go_unsafe_pointer"},
		"exactness_blockers":                       []string{"go_unsafe_pointer"},
		"implemented_interfaces":                   []string{"Speaker"},
		"implemented_interfaces_resolution_method": "scip",
		"dead_code_root_kinds":                     []string{"go.gin_handler"},
		"framework":                                "gin",
		"scip_symbol":                              "scip-go gopath example.com/x .Dog#",
	}
	result, err := Materialize(Input{
		RepoID:       "repository:r_test",
		SourceSystem: "git",
		Files: []File{{
			Path:     "a.go",
			Body:     "package x\n\ntype Dog struct{}\n",
			Digest:   "deadbeef",
			Language: "go",
			EntityBuckets: map[string][]Entity{
				"structs": {{
					Name: "Dog", LineNumber: 3, EndLine: 3,
					Language: "go", Metadata: metadata,
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	if len(result.Entities) != 1 {
		t.Fatalf("entities = %d, want 1", len(result.Entities))
	}
	got := result.Entities[0].Metadata
	for key, want := range metadata {
		value, ok := got[key]
		if !ok {
			t.Fatalf("metadata key %q dropped during materialization", key)
		}
		switch typed := want.(type) {
		case []string:
			list, ok := value.([]string)
			if !ok || len(list) != len(typed) {
				t.Fatalf("metadata[%q] = %#v, want %v", key, value, want)
			}
			for i := range typed {
				if list[i] != typed[i] {
					t.Fatalf("metadata[%q] = %#v, want %v", key, value, want)
				}
			}
		default:
			if value != want {
				t.Fatalf("metadata[%q] = %#v, want %#v", key, value, want)
			}
		}
	}
}
