// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
)

func TestSnapshotFreshnessHintAndRepositoryFactDeltaIncremental(t *testing.T) {
	t.Parallel()

	legacy := RepositorySnapshot{
		RepoPath:                "/tmp/repo",
		FileCount:               1,
		Delta:                   true,
		DeltaBaselineCommitSHA:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		DeltaUnionBaseCommitSHA: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		DeltaRelativePaths:      []string{"service.py"},
	}
	incremental := legacy
	incremental.DeltaIncremental = true

	legacyHint := snapshotFreshnessHintForVersion(legacy, "v-test")
	incHint := snapshotFreshnessHintForVersion(incremental, "v-test")
	if legacyHint == incHint {
		t.Fatalf("incremental freshness hint matched legacy hint %q", legacyHint)
	}

	env := facts.Envelope{
		FactKind: "repository",
		Payload:  map[string]any{"delta_generation": true},
	}
	markDeltaIncrementalRepositoryFact(&env)
	if env.Payload["delta_incremental"] != true {
		t.Fatalf("marked payload delta_incremental = %#v, want true", env.Payload["delta_incremental"])
	}
}
