// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package submodule

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
)

func TestSubmoduleCandidateExtractionAndEmission(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	gmPath := filepath.Join(dir, ".gitmodules")
	body := "[submodule \"libs/core\"]\n\tpath = libs/core\n\turl = https://github.com/acme/core.git\n"
	if err := os.WriteFile(gmPath, []byte(body), 0o644); err != nil {
		t.Fatalf("write .gitmodules: %v", err)
	}

	remaining, rels := ExtractGitmodulesCandidateFiles(dir, []discovery.FileWithSize{
		{Path: filepath.Join(dir, "main.go"), Size: 10},
		{Path: gmPath, Size: int64(len(body))},
	})
	if len(remaining) != 1 || len(rels) != 1 || rels[0] != ".gitmodules" {
		t.Fatalf("ExtractGitmodulesCandidateFiles = (%d, %v)", len(remaining), rels)
	}

	metas := GitmodulesFileMetasForPaths(dir, rels, "deadbeef")
	if len(metas) != 1 || metas[0].Digest == "" {
		t.Fatalf("GitmodulesFileMetasForPaths = %+v", metas)
	}

	candidates := map[string]string{}
	NoteSubmoduleCandidate(candidates, ".gitmodules", body)
	NoteSubmoduleCandidate(candidates, "main.go", "package main\n")

	ch := make(chan facts.Envelope, 16)
	var count atomic.Int64
	w := model.NewFactStreamWriter(ch, &count, "")
	EmitSubmoduleFactsForCandidates(context.Background(), w, "repository:r_12345678", dir, "deadbeef", "scope:1", "gen:1", time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC), candidates)
	close(ch)

	if count.Load() != 1 {
		t.Fatalf("emitted %d submodule facts, want 1", count.Load())
	}
}
