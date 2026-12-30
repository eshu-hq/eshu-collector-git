// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package shape

import "testing"

func TestMaterializeExcludesFixtureExampleAndPatchCrossplaneEntities(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name            string
		path            string
		wantEntityCount int
		wantPurge       bool
	}{
		{
			name:            "real composition retained",
			path:            "compositions/rds/composition.yaml",
			wantEntityCount: 2,
		},
		{
			name:            "attestations path retained",
			path:            "attestations/composition.yaml",
			wantEntityCount: 2,
		},
		{
			name:            "hyphenated test in service name retained",
			path:            "api-node-ab-test-proxy/xrd.yaml",
			wantEntityCount: 2,
		},
		{
			name:            "testdata directory excluded",
			path:            "testdata/trees/crossplane/composition.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "tests directory excluded",
			path:            "argocd/kyverno/tests/composition.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "singular test directory excluded",
			path:            "pkg/test/xrd.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "examples directory excluded",
			path:            "examples/composition.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "singular example directory excluded",
			path:            "example/composition.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "fixtures directory excluded",
			path:            "__fixtures__/composition.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "kustomize patch yaml excluded",
			path:            "overlays/prod/rds-patch.yaml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "kustomize patch yml excluded",
			path:            "overlays/prod/rds-patch.yml",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "leading dot slash and backslashes normalized",
			path:            `.\example\composition.yaml`,
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "uppercase segment and patch suffix excluded",
			path:            "TESTS/overlays/RDS-PATCH.YML",
			wantEntityCount: 0,
			wantPurge:       true,
		},
		{
			name:            "bare patch.yaml without hyphen retained",
			path:            "compositions/rds/patch.yaml",
			wantEntityCount: 2,
		},
		{
			name:            "basename testdata without directory segment retained",
			path:            "testdata",
			wantEntityCount: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := Materialize(Input{
				RepoID:       "repository:r_test",
				SourceSystem: "git",
				Files: []File{{
					Path:     tc.path,
					Language: "yaml",
					Body:     "apiVersion: apiextensions.crossplane.io/v1\nkind: Composition\n",
					EntityBuckets: map[string][]Entity{
						"crossplane_xrds": {{
							Name:       "xrd-test",
							LineNumber: 1,
						}},
						"crossplane_compositions": {{
							Name:       "comp-test",
							LineNumber: 1,
						}},
					},
				}},
			})
			if err != nil {
				t.Fatalf("Materialize(%q): %v", tc.path, err)
			}
			if len(got.Entities) != tc.wantEntityCount {
				t.Fatalf("len(Entities) = %d, want %d (entities=%+v)", len(got.Entities), tc.wantEntityCount, got.Entities)
			}
			if len(got.Records) != 1 {
				t.Fatalf("len(Records) = %d, want 1", len(got.Records))
			}
			if got.Records[0].PurgeEntities != tc.wantPurge {
				t.Fatalf("Records[0].PurgeEntities = %v, want %v", got.Records[0].PurgeEntities, tc.wantPurge)
			}
		})
	}
}

func TestMaterializeRetainsNonCrossplaneEntitiesAtExcludedPaths(t *testing.T) {
	t.Parallel()

	got, err := Materialize(Input{
		RepoID:       "repository:r_test",
		SourceSystem: "git",
		Files: []File{{
			Path:     "example/claim.yaml",
			Language: "yaml",
			Body:     "apiVersion: aws.bgrp.io/v1alpha1\nkind: S3Bucket\n",
			EntityBuckets: map[string][]Entity{
				"k8s_resources": {{
					Name:       "sample-claim",
					LineNumber: 1,
				}},
				"crossplane_compositions": {{
					Name:       "comp-test",
					LineNumber: 1,
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("Materialize: %v", err)
	}
	if len(got.Entities) != 1 || got.Entities[0].EntityType != "K8sResource" {
		t.Fatalf("Entities = %+v, want only K8sResource retained", got.Entities)
	}
	if got.Records[0].PurgeEntities {
		t.Fatal("Records[0].PurgeEntities = true, want false when non-Crossplane entities remain")
	}
}
