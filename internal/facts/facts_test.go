// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package facts

import (
	"testing"
	"time"
)

func TestEnvelopeCloneAndStableIDAndSchemaVersions(t *testing.T) {
	t.Parallel()

	env := Envelope{
		FactID:           StableID("test", map[string]any{"k": "v"}),
		ScopeID:          "scope-1",
		GenerationID:     "gen-1",
		FactKind:         "file",
		StableFactKey:    "file:r1:main.go",
		SourceConfidence: SourceConfidenceObserved,
		ObservedAt:       time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		Payload: map[string]any{
			"nested": map[string]any{"a": "b"},
			"list":   []any{map[string]any{"x": 1}},
		},
		SourceRef: Ref{ScopeID: "scope-1", GenerationID: "gen-1"},
	}
	if env.ScopeGenerationKey() != "scope-1:gen-1" {
		t.Fatalf("ScopeGenerationKey = %q", env.ScopeGenerationKey())
	}
	if env.SourceRef.ScopeGenerationKey() != "scope-1:gen-1" {
		t.Fatalf("SourceRef.ScopeGenerationKey = %q", env.SourceRef.ScopeGenerationKey())
	}
	cloned := env.Clone()
	cloned.Payload["nested"].(map[string]any)["a"] = "mutated"
	if env.Payload["nested"].(map[string]any)["a"] != "b" {
		t.Fatal("Envelope.Clone did not deep-copy nested map")
	}

	versions := SupportedSchemaVersions()
	if versions["documentation_section"] != "1.1.0" {
		t.Fatalf("documentation_section schema = %q, want 1.1.0", versions["documentation_section"])
	}
	if versions[CodeownersOwnershipFactKind] != CodeownersSchemaVersionV1 {
		t.Fatalf("codeowners schema = %q", versions[CodeownersOwnershipFactKind])
	}
	if v, ok := ServiceCatalogSchemaVersion(ServiceCatalogEntityFactKind); !ok || v != ServiceCatalogSchemaVersionV1 {
		t.Fatalf("ServiceCatalogSchemaVersion = (%q, %v)", v, ok)
	}
	if _, ok := ServiceCatalogSchemaVersion("unknown.kind"); ok {
		t.Fatal("ServiceCatalogSchemaVersion(unknown) = true, want false")
	}
}
