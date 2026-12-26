// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitHelper(t *testing.T, dir string, args ...string) string {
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

func TestWorkspaceCloneFetchDeltaAndCopy(t *testing.T) {
	t.Parallel()

	src := t.TempDir()
	runGitHelper(t, src, "init", "-b", "main")
	for _, f := range []struct{ path, body string }{
		{"a.go", "package a\n"},
		{"b.go", "package a\n"},
		{"c.go", "package a\n"},
		{"d.go", "package a\n"},
		{".gitignore", "ignored.txt\nforced.txt\n"},
		{"ignored.txt", "untracked\n"},
		{"forced.txt", "tracked despite gitignore\n"},
		{".eshuignore", "opted_out.go\n"},
		{"opted_out.go", "package optedout\n"},
	} {
		full := filepath.Join(src, f.path)
		if err := os.WriteFile(full, []byte(f.body), 0o644); err != nil {
			t.Fatalf("write %s: %v", f.path, err)
		}
	}
	runGitHelper(t, src, "add", "a.go", "b.go", "c.go", "d.go", ".gitignore", ".eshuignore", "opted_out.go")
	runGitHelper(t, src, "add", "-f", "forced.txt")
	runGitHelper(t, src, "commit", "-m", "init")
	c1 := runGitHelper(t, src, "rev-parse", "HEAD")

	// Clean worktree check (ignored.txt is gitignored so status is clean).
	clean, err := IsCleanWorktree(context.Background(), src)
	if err != nil || !clean {
		t.Fatalf("IsCleanWorktree() = (%v, %v), want (true, nil)", clean, err)
	}

	// Managed copy: keeps forced.txt, skips ignored.txt & opted_out.go, verifies commit SHA.
	copyDest := filepath.Join(t.TempDir(), "copy")
	res, err := CopyManagedRepository(context.Background(), src, copyDest)
	if err != nil {
		t.Fatalf("CopyManagedRepository failed: %v", err)
	}
	if res.SourceCommitSHA != c1 {
		t.Fatalf("SourceCommitSHA = %q, want %q", res.SourceCommitSHA, c1)
	}
	if _, err := os.Stat(filepath.Join(copyDest, "forced.txt")); err != nil {
		t.Fatalf("expected tracked forced.txt in managed copy: %v", err)
	}
	if _, err := os.Stat(filepath.Join(copyDest, "ignored.txt")); !os.IsNotExist(err) {
		t.Fatal("expected untracked ignored.txt to be skipped")
	}
	if _, err := os.Stat(filepath.Join(copyDest, "opted_out.go")); !os.IsNotExist(err) {
		t.Fatal("expected .eshuignore opted_out.go to be skipped")
	}

	// Clone into a fresh checkout, then push commit 2 and FetchAndCheckout.
	bare := filepath.Join(t.TempDir(), "remote.git")
	runGitHelper(t, src, "clone", "--bare", src, bare)
	cloneDir := filepath.Join(t.TempDir(), "clone")
	if err := Clone(context.Background(), bare, cloneDir, "main", GitOptions{}, Credentials{}); err != nil {
		t.Fatalf("Clone failed: %v", err)
	}
	if got, err := HeadCommitSHA(context.Background(), cloneDir); err != nil || got != c1 {
		t.Fatalf("HeadCommitSHA() = (%q, %v), want %q", got, err, c1)
	}

	// Commit 2 on src, push to bare, fetch into cloneDir.
	if err := os.WriteFile(filepath.Join(src, "a.go"), []byte("package a\n// changed\n"), 0o644); err != nil {
		t.Fatalf("modify a.go: %v", err)
	}
	runGitHelper(t, src, "add", "a.go")
	runGitHelper(t, src, "commit", "-m", "update a")
	runGitHelper(t, src, "push", bare, "main")
	c2, err := FetchAndCheckout(context.Background(), cloneDir, "main", GitOptions{}, Credentials{})
	if err != nil || c2 == c1 {
		t.Fatalf("FetchAndCheckout() = (%q, %v), want new commit != %q", c2, err, c1)
	}

	delta := ResolveDelta(context.Background(), cloneDir, c1, c1, c2, false, false)
	if !delta.Delta || delta.FallbackReason != "" {
		t.Fatalf("ResolveDelta = %+v, want delta=true", delta)
	}
	if len(delta.ChangedFileTargets) != 1 || !strings.HasSuffix(delta.ChangedFileTargets[0], "a.go") {
		t.Fatalf("ChangedFileTargets = %v, want [a.go]", delta.ChangedFileTargets)
	}

	// Forced reconcile fallback.
	reconcileDelta := ResolveDelta(context.Background(), cloneDir, c1, c1, c2, true, false)
	if reconcileDelta.Delta || reconcileDelta.FallbackReason != DeltaFallbackForcedReconcile {
		t.Fatalf("forced reconcile delta = %+v, want %q", reconcileDelta, DeltaFallbackForcedReconcile)
	}
}

func TestSanitizeStderrRedactsTokenAndUserinfo(t *testing.T) {
	t.Parallel()

	creds := Credentials{Token: "ghp_SUPERSECRET999"}
	raw := "fatal: unable to access 'https://user:ghp_SUPERSECRET999@github.com/acme/repo.git/': 403"
	got := sanitizeStderr(raw, creds)
	if strings.Contains(got, "ghp_SUPERSECRET999") {
		t.Fatalf("sanitizeStderr leaked token: %q", got)
	}
}
