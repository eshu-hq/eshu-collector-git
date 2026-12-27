// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package shape

import (
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/content"
)

func TestMaterializeDeduplicatesCollapsedManifestEntityIDs(t *testing.T) {
	t.Parallel()

	depMeta := map[string]any{
		"config_kind":     "dependency",
		"package_manager": "pypi",
		"section":         "requirements.txt",
		"value":           "==2.32.0",
		"dev_dependency":  false,
	}
	firstID := content.CanonicalEntityIDWithMetadata("repository:r_demo", "requirements.txt", "Variable", "requests", 2, depMeta)
	secondID := content.CanonicalEntityIDWithMetadata("repository:r_demo", "requirements.txt", "Variable", "requests", 5, depMeta)
	if firstID != secondID {
		t.Fatalf("precondition failed: expected line-independent dependency EntityIDs to collapse (%q != %q)", firstID, secondID)
	}

	result, err := Materialize(Input{
		RepoID:       "repository:r_demo",
		SourceSystem: "git",
		Files: []File{{
			Path:         "requirements.txt",
			Body:         "# deps\nrequests==2.32.0\n# dup\n\nrequests==2.32.0\n",
			Digest:       "digest-req",
			Language:     "python_requirements",
			ArtifactType: "package_manifest",
			EntityBuckets: map[string][]Entity{
				"variables": {
					{Name: "requests", LineNumber: 2, EndLine: 2, Metadata: depMeta},
					{Name: "requests", LineNumber: 5, EndLine: 5, Metadata: depMeta},
				},
			},
		}},
	})
	if err != nil {
		t.Fatalf("Materialize() error = %v", err)
	}

	if got := len(result.Entities); got != 1 {
		t.Fatalf("len(result.Entities) = %d, want 1 (collapsed duplicate EntityID deduplicated)", got)
	}
	if result.Entities[0].EntityID != firstID {
		t.Fatalf("EntityID = %q, want %q", result.Entities[0].EntityID, firstID)
	}
	if result.Entities[0].StartLine != 2 {
		t.Fatalf("StartLine = %d, want first occurrence line 2", result.Entities[0].StartLine)
	}
}
