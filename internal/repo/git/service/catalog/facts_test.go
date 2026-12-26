// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
)

func TestEmitServiceCatalogFactsForContentFile(t *testing.T) {
	t.Parallel()

	ch := make(chan facts.Envelope, 32)
	var count atomic.Int64
	w := model.NewFactStreamWriter(ch, &count, "")
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	backstage := `apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: billing-api
spec:
  type: service
  lifecycle: production
  owner: team-billing
`
	EmitServiceCatalogFactsForContentFile(w, "scope:billing", "gen-1", now, "catalog-info.yaml", backstage)
	EmitServiceCatalogFactsForContentFile(w, "scope:billing", "gen-1", now, "README.md", "# Not a catalog")
	close(ch)

	if count.Load() < 2 {
		t.Fatalf("emitted %d service catalog facts, want >= 2", count.Load())
	}
}
