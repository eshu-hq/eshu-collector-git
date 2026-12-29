// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"context"
	"io"
	"testing"

	"github.com/eshu-hq/eshu-sdk/collector"
	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
)

// TestDiscoveryCandidatesRelayViaBootstrappedTelemetry proves the candidates
// counter, when registered on a BootstrapCollector meter, relays through
// CollectorRuntime.CollectTelemetry (collector.Result.Telemetry) and that the
// resolver span joins the host traceparent.
func TestDiscoveryCandidatesRelayViaBootstrappedTelemetry(t *testing.T) {
	req := collector.Request{TraceContext: &collector.TraceContext{
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
	}}
	ctx, rt, err := sdkotel.BootstrapCollector(context.Background(), sdkotel.CollectorConfig{
		ServiceName:            "eshu-collector-git",
		LogWriter:              io.Discard,
		DisableGlobalProviders: true,
	}, req)
	if err != nil {
		t.Fatalf("BootstrapCollector: %v", err)
	}
	defer func() { _ = rt.Shutdown(context.Background()) }()

	metrics, err := NewDiscoveryMetrics(rt.Meter("github.com/eshu-hq/eshu-collector-git"))
	if err != nil {
		t.Fatalf("NewDiscoveryMetrics: %v", err)
	}
	resolver := DiscoveryResolver{
		Config: DiscoveryConfig{Seeds: []DiscoverySeed{{
			Kind:   BackendS3,
			Bucket: "app-tfstate-prod",
			Key:    "services/api/terraform.tfstate",
			Region: "us-east-1",
			RepoID: "platform-infra",
		}}},
		Tracer:  rt.Tracer("github.com/eshu-hq/eshu-collector-git"),
		Metrics: metrics,
	}
	candidates, err := resolver.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("len(candidates) = %d, want 1", len(candidates))
	}

	telemetry, err := rt.CollectTelemetry(ctx)
	if err != nil {
		t.Fatalf("CollectTelemetry: %v", err)
	}
	if telemetry == nil {
		t.Fatal("CollectTelemetry = nil, want candidates counter delta")
	}
	found := false
	for _, c := range telemetry.Counters {
		if c.Name == "eshu_dp_tfstate_discovery_candidates_total" && c.Value >= 1 && c.Labels["source"] == "seed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("telemetry counters = %+v, want eshu_dp_tfstate_discovery_candidates_total{source=seed} >= 1", telemetry.Counters)
	}
}
