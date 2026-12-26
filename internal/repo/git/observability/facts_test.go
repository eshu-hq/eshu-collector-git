// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package observability

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
)

func TestEmitObservabilityFactsForFile(t *testing.T) {
	t.Parallel()

	fileData := map[string]any{
		"path": "/repo/monitoring/dashboards.yaml",
		"observability_declared_dashboards": []map[string]any{
			{
				"name":        "orders-latency",
				"namespace":   "observability",
				"uid":         "dash-orders-1",
				"title":       "Orders Latency",
				"source_tool": "grafana_operator",
				"line_number": 1,
			},
		},
		"observability_declared_alert_rules": []map[string]any{
			{
				"name":        "orders-high-5xx",
				"namespace":   "observability",
				"source_tool": "prometheus_operator",
				"line_number": 20,
			},
		},
	}

	if got := ObservabilityFactCount([]map[string]any{fileData}); got == 0 {
		t.Fatalf("ObservabilityFactCount = %d, want > 0", got)
	}

	ch := make(chan facts.Envelope, 16)
	var count atomic.Int64
	w := model.NewFactStreamWriter(ch, &count, "")
	EmitObservabilityFactsForFile(w, "/repo", "repository:r_12345678", "scope:1", "gen:1", time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC), fileData, "deadbeef")
	close(ch)

	if count.Load() < 2 {
		t.Fatalf("emitted %d observability facts, want >= 2", count.Load())
	}
}
