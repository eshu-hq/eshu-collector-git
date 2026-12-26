// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"encoding/json"
	"sync"
	"testing"
)

// TestConcurrentStreamCollectBacklogDeterminism drives 8 concurrent streaming
// v1alpha4 collections (each running with parse_workers=4) released simultaneously
// on a start barrier over the multi-language Git fixture repository, proving
// race-freedom, bounded completion without deadlock/starvation, and byte-identical
// emitted fact identities across every concurrent worker.
func TestConcurrentStreamCollectBacklogDeterminism(t *testing.T) {
	t.Parallel()

	repoDir, _ := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)
	const remoteURL = "https://github.com/acme/orders.git"
	const workers = 8

	type workerResult struct {
		factJSON      string
		freshnessHint string
		factCount     int
	}
	results := make([]workerResult, workers)
	errs := make([]error, workers)

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			claim := makeClaim("scope:contention", "gen-contention")
			factsOut, _, term, _, _ := runStreamCollect(t, claim, contract, map[string]any{
				"repo_path":     repoDir,
				"remote_url":    remoteURL,
				"parse_workers": 4,
			})
			raw, err := json.Marshal(factsOut)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = workerResult{
				factJSON:      string(raw),
				freshnessHint: term.Generation.FreshnessHint,
				factCount:     len(factsOut),
			}
		}(i)
	}
	close(start)
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if results[i].factCount == 0 {
			t.Fatalf("worker %d emitted 0 facts", i)
		}
		if i > 0 {
			if results[i].freshnessHint != results[0].freshnessHint {
				t.Fatalf("worker %d freshness_hint = %q, want %q", i, results[i].freshnessHint, results[0].freshnessHint)
			}
			if results[i].factJSON != results[0].factJSON {
				t.Fatalf("worker %d canonicalized fact stream diverged from worker 0", i)
			}
		}
	}
}
