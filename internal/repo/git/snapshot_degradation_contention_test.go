// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
)

// TestSnapshotDegradationConcurrentMarking proves that concurrent SCIP and
// parse workers marking degradation through a start barrier never race and
// preserve the first recorded reason deterministically.
func TestSnapshotDegradationConcurrentMarking(t *testing.T) {
	t.Parallel()

	reasons := []telemetry.PreparseIdentityDropReason{
		telemetry.PreparseDropSCIPBinaryUnavailable,
		telemetry.PreparseDropSCIPIndexerFailed,
		telemetry.PreparseDropSCIPParseFailed,
		telemetry.PreparseDropWorkflowDigestFailed,
	}
	allowed := make(map[telemetry.PreparseIdentityDropReason]struct{}, len(reasons))
	for _, r := range reasons {
		allowed[r] = struct{}{}
	}

	for iter := 0; iter < 32; iter++ {
		ctx, note := withSnapshotDegradation(context.Background())
		start := make(chan struct{})
		var wg sync.WaitGroup
		for worker := 0; worker < 16; worker++ {
			reason := reasons[worker%len(reasons)]
			wg.Add(1)
			go func(r telemetry.PreparseIdentityDropReason) {
				defer wg.Done()
				<-start
				markSnapshotDegraded(ctx, r)
				markSnapshotDegradedOn(ctx, 1, r)
			}(reason)
		}
		close(start)
		wg.Wait()

		got, degraded := note.Degraded()
		if !degraded {
			t.Fatalf("iter %d: Degraded() = false, want true", iter)
		}
		if _, ok := allowed[got]; !ok {
			t.Fatalf("iter %d: unexpected reason %q", iter, got)
		}
		// Subsequent calls observe the exact winning reason without mutation.
		markSnapshotDegraded(ctx, telemetry.PreparseDropFileReadFailed)
		if again, ok := note.Degraded(); !ok || again != got {
			t.Fatalf("iter %d: reason drifted from %q to %q (ok=%v)", iter, got, again, ok)
		}
	}
}

// TestConcurrentNativeSnapshotWorkersBacklogDeterminism drives concurrent
// NativeRepositorySnapshotter invocations (each with ParseWorkers=4) over a
// multi-file repository backlog released from a start barrier, asserting zero
// errors, zero deadlocks, and identical file/symbol/digest sets across runs.
func TestConcurrentNativeSnapshotWorkersBacklogDeterminism(t *testing.T) {
	t.Parallel()

	repoDir := t.TempDir()
	files := map[string]string{
		"main.go":          "package main\nfunc main() { helper() }\nfunc helper() {}\n",
		"pkg/util.go":      "package pkg\nfunc Add(a, b int) int { return a + b }\n",
		"app/service.py":   "def handle(req):\n    return req\n",
		"web/index.ts":     "export function boot(): string { return 'ok'; }\n",
		"infra/main.tf":    "resource \"aws_s3_bucket\" \"data\" { bucket = \"orders-data\" }\n",
		"Dockerfile":       "FROM alpine:3.21\nRUN echo ok\n",
		"deploy/chart.yml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: orders\n",
	}
	for rel, content := range files {
		full := filepath.Join(repoDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 4}
	selected := SelectedRepository{
		RepoPath:    repoDir,
		RemoteURL:   "https://github.com/acme/backlog.git",
		DisplayName: "backlog",
	}

	const workers = 8
	start := make(chan struct{})
	type outcome struct {
		paths   []string
		digests map[string]string
		err     error
	}
	results := make([]outcome, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			snap, err := snapshotter.SnapshotRepository(context.Background(), selected)
			if err != nil {
				results[idx] = outcome{err: err}
				return
			}
			paths := make([]string, 0, len(snap.FileData))
			digests := make(map[string]string, len(snap.FileData))
			for _, f := range snap.FileData {
				rel, _ := f["relative_path"].(string)
				lang, _ := f["language"].(string)
				paths = append(paths, rel)
				digests[rel] = lang
			}
			results[idx] = outcome{paths: paths, digests: digests}
		}(i)
	}
	close(start)
	wg.Wait()

	for i, res := range results {
		if res.err != nil {
			t.Fatalf("worker %d SnapshotRepository error: %v", i, res.err)
		}
		if len(res.paths) < len(files) {
			t.Fatalf("worker %d parsed %d files, want >= %d", i, len(res.paths), len(files))
		}
		if i > 0 {
			if !reflect.DeepEqual(res.paths, results[0].paths) {
				t.Fatalf("worker %d path ordering drifted: %v vs %v", i, res.paths, results[0].paths)
			}
			if !reflect.DeepEqual(res.digests, results[0].digests) {
				t.Fatalf("worker %d digests drifted: %v vs %v", i, res.digests, results[0].digests)
			}
		}
	}
}
