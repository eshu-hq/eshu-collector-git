// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codeowners

import (
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
)

func TestCodeownersCandidateExtractionAndEmission(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	coPath := filepath.Join(dir, ".github", "CODEOWNERS")
	if err := os.MkdirAll(filepath.Dir(coPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(coPath, []byte("* @acme/platform\n/infra/ @acme/infra\n"), 0o644); err != nil {
		t.Fatalf("write CODEOWNERS: %v", err)
	}

	remaining, rels := ExtractCodeownersCandidateFiles(dir, []discovery.FileWithSize{
		{Path: filepath.Join(dir, "main.go"), Size: 10},
		{Path: coPath, Size: 38},
	})
	if len(remaining) != 1 || len(rels) != 1 || rels[0] != ".github/CODEOWNERS" {
		t.Fatalf("ExtractCodeownersCandidateFiles = (%d, %v)", len(remaining), rels)
	}

	metas, failures := CodeownersFileMetasWithReadFailures(dir, rels, "deadbeef")
	if failures != 0 || len(metas) != 1 || metas[0].Digest == "" {
		t.Fatalf("CodeownersFileMetasForPathsWithReadFailures = (%+v, %d)", metas, failures)
	}

	candidates := map[string]string{}
	NoteCodeownersCandidate(candidates, ".github/CODEOWNERS", "* @acme/platform\n/infra/ @acme/infra\n")
	NoteCodeownersCandidate(candidates, "main.go", "package main\n")
	if len(candidates) != 1 {
		t.Fatalf("candidates count = %d, want 1", len(candidates))
	}

	ch := make(chan facts.Envelope, 16)
	var count atomic.Int64
	w := model.NewFactStreamWriter(ch, &count, "")
	EmitCodeownersFactsForCandidates(w, "repository:r_12345678", "scope:1", "gen:1", time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC), candidates)
	close(ch)
	if count.Load() != 2 {
		t.Fatalf("emitted %d codeowners facts, want 2", count.Load())
	}
}
