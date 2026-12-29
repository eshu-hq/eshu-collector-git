// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit

import (
	"context"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"gopkg.in/yaml.v3"

	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-collector-git/internal/tfstate"
)

// TestManifestTelemetryPrefixAndDocsCoverAllMetrics records one sample on
// every registered instrument (38 satellite instruments plus the
// Terraform-state discovery candidates counter) and proves the manifest
// metricsPrefix covers all 39 families and every family and span is
// documented in docs/reference/telemetry.md.
func TestManifestTelemetryPrefixAndDocsCoverAllMetrics(t *testing.T) {
	t.Parallel()

	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	meter := provider.Meter("github.com/eshu-hq/eshu-collector-git")

	instruments, err := telemetry.NewInstruments(meter)
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}
	ctx := context.Background()
	fields := reflect.ValueOf(instruments).Elem()
	for i := 0; i < fields.NumField(); i++ {
		switch inst := fields.Field(i).Interface().(type) {
		case metric.Int64Counter:
			if inst != nil {
				inst.Add(ctx, 1)
			}
		case metric.Float64Histogram:
			if inst != nil {
				inst.Record(ctx, 0.001)
			}
		default:
			t.Fatalf("Instruments field %s has unexpected type %T", fields.Type().Field(i).Name, inst)
		}
	}
	discoveryMetrics, err := tfstate.NewDiscoveryMetrics(meter)
	if err != nil {
		t.Fatalf("NewDiscoveryMetrics: %v", err)
	}
	discoveryMetrics.RecordCandidates(ctx, tfstate.DiscoveryCandidateSourceSeed, 1)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	names := []string{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			names = append(names, m.Name)
		}
	}
	sort.Strings(names)
	if len(names) != 39 {
		t.Fatalf("registered metric families = %d, want 39 (%v)", len(names), names)
	}

	var manifest struct {
		Spec struct {
			Telemetry struct {
				MetricsPrefix string `yaml:"metricsPrefix"`
			} `yaml:"telemetry"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(ManifestYAML, &manifest); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	prefix := manifest.Spec.Telemetry.MetricsPrefix
	if prefix == "" {
		t.Fatal("manifest spec.telemetry.metricsPrefix is empty")
	}

	doc, err := os.ReadFile("docs/reference/telemetry.md")
	if err != nil {
		t.Fatalf("read telemetry doc: %v", err)
	}
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) {
			t.Errorf("metric %q does not carry manifest metricsPrefix %q", name, prefix)
		}
		if !strings.Contains(string(doc), "`"+name+"`") {
			t.Errorf("metric %q missing from docs/reference/telemetry.md", name)
		}
	}
	for _, span := range []string{
		"git.satellite.collect",
		telemetry.SpanCollectorSnapshotStage,
		telemetry.SpanTerraformStateDiscoveryResolve,
		"git.resolve_cache.lookup",
	} {
		if !strings.Contains(string(doc), "`"+span+"`") {
			t.Errorf("span %q missing from docs/reference/telemetry.md", span)
		}
	}
}
