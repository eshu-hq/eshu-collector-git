// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func runDeltaGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestResolveIncrementalDeltaDiffsActiveToHeadAndEnforcesHalfValve(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runDeltaGit(t, dir, "init", "-b", "main")
	for _, name := range []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package p\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	runDeltaGit(t, dir, "add", ".")
	runDeltaGit(t, dir, "commit", "-m", "base")
	fullSHA := runDeltaGit(t, dir, "rev-parse", "HEAD")

	// D1 modifies a.go.
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p\n// d1\n"), 0o600); err != nil {
		t.Fatalf("write a.go: %v", err)
	}
	runDeltaGit(t, dir, "add", "a.go")
	runDeltaGit(t, dir, "commit", "-m", "d1")
	d1SHA := runDeltaGit(t, dir, "rev-parse", "HEAD")

	// D2 modifies b.go only; incremental delta must contain ONLY b.go (not a.go).
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("package p\n// d2\n"), 0o600); err != nil {
		t.Fatalf("write b.go: %v", err)
	}
	runDeltaGit(t, dir, "add", "b.go")
	runDeltaGit(t, dir, "commit", "-m", "d2")
	d2SHA := runDeltaGit(t, dir, "rev-parse", "HEAD")

	inc := ResolveIncrementalDelta(context.Background(), dir, d1SHA, fullSHA, d2SHA, false, false)
	if !inc.Delta || inc.FallbackReason != "" {
		t.Fatalf("ResolveIncrementalDelta(D2) = %+v, want Delta=true", inc)
	}
	wantChanged := []string{filepath.Join(dir, "b.go")}
	if !reflect.DeepEqual(inc.ChangedFileTargets, wantChanged) {
		t.Fatalf("incremental ChangedFileTargets = %v, want %v", inc.ChangedFileTargets, wantChanged)
	}

	// D3 modifies c.go -> cumulative F..D3 touches 3/6 (50%) -> triggers half valve.
	if err := os.WriteFile(filepath.Join(dir, "c.go"), []byte("package p\n// d3\n"), 0o600); err != nil {
		t.Fatalf("write c.go: %v", err)
	}
	runDeltaGit(t, dir, "add", "c.go")
	runDeltaGit(t, dir, "commit", "-m", "d3")
	d3SHA := runDeltaGit(t, dir, "rev-parse", "HEAD")

	valved := ResolveIncrementalDelta(context.Background(), dir, d2SHA, fullSHA, d3SHA, false, false)
	if valved.Delta || valved.FallbackReason != DeltaFallbackDeltaExceedsBaseHalf {
		t.Fatalf("ResolveIncrementalDelta(D3 at 50%%) = %+v, want fallback %q", valved, DeltaFallbackDeltaExceedsBaseHalf)
	}
}
