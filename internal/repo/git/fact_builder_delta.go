// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"path/filepath"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
)

func fileTombstoneEnvelope(
	repoPath string,
	repoID string,
	scopeID string,
	generationID string,
	observedAt time.Time,
	relativePath string,
	isDependency bool,
) facts.Envelope {
	relativePath = filepath.ToSlash(filepath.Clean(relativePath))
	payload := map[string]any{
		"graph_id":      repoID + ":" + relativePath,
		"graph_kind":    "file",
		"repo_id":       repoID,
		"relative_path": relativePath,
		"is_dependency": isDependency,
	}
	envelope := model.FactEnvelope(
		"file",
		scopeID,
		generationID,
		observedAt,
		"file:"+repoID+":"+relativePath,
		payload,
		filepath.Join(repoPath, filepath.FromSlash(relativePath)),
	)
	envelope.IsTombstone = true
	return envelope
}

func contentTombstoneEnvelope(
	repoPath string,
	repoID string,
	scopeID string,
	generationID string,
	observedAt time.Time,
	relativePath string,
) facts.Envelope {
	relativePath = filepath.ToSlash(filepath.Clean(relativePath))
	payload := map[string]any{
		"content_path":   relativePath,
		"content_digest": "",
		"repo_id":        repoID,
	}
	envelope := model.FactEnvelope(
		"content",
		scopeID,
		generationID,
		observedAt,
		"content:"+repoID+":"+relativePath,
		payload,
		filepath.Join(repoPath, filepath.FromSlash(relativePath)),
	)
	envelope.IsTombstone = true
	return envelope
}

// markDeltaIncrementalRepositoryFact stamps delta_incremental=true onto delta
// repository facts emitted by the v2 incremental path so Postgres readers can
// distinguish chained incremental deltas from legacy cumulative deltas.
func markDeltaIncrementalRepositoryFact(envelope *facts.Envelope) {
	if envelope == nil || envelope.Payload == nil {
		return
	}
	envelope.Payload["delta_incremental"] = true
}
