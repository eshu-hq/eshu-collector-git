// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

func TestNewInstrumentsRegistersAllMetrics(t *testing.T) {
	t.Parallel()

	if _, err := NewInstruments(nil); err == nil {
		t.Fatal("NewInstruments(nil) = nil, want error")
	}
	mp := sdkmetric.NewMeterProvider()
	inst, err := NewInstruments(mp.Meter("test"))
	if err != nil {
		t.Fatalf("NewInstruments failed: %v", err)
	}
	if inst.SCIPArtifactsIngested == nil || inst.SCIPArtifactsSkipped == nil || inst.SCIPEdgesEmitted == nil {
		t.Fatal("expected prebuilt SCIP metric instruments to be initialized")
	}
	if SnapshotStagePrebuiltSCIP != "prebuilt_scip" || SnapshotStageGoTypes != "go_types" {
		t.Fatalf("exact stage constants = %q/%q", SnapshotStagePrebuiltSCIP, SnapshotStageGoTypes)
	}
	if inst.ContentBodyWithheld == nil {
		t.Fatal("expected eshu_dp_collector_content_body_withheld_total instrument to be initialized")
	}
	if inst.ContentStorePolicyFiles == nil || inst.FilesParsed == nil || inst.FactsEmitted == nil || inst.CollectorSnapshotStageDuration == nil {
		t.Fatal("expected core metric instruments to be initialized")
	}
	if got := ContentEntitySourceFileKind("Variable", "", "dependency"); got != SourceFileKindPackageManifest {
		t.Fatalf("ContentEntitySourceFileKind = %q, want %q", got, SourceFileKindPackageManifest)
	}
	if got := ContentEntitySourceFileKind("Function", "", ""); got != SourceFileKindCode {
		t.Fatalf("ContentEntitySourceFileKind = %q, want %q", got, SourceFileKindCode)
	}
	if got := ContentEntitySourceFileKind("Resource", "terraform_hcl", ""); got != SourceFileKindConfig {
		t.Fatalf("ContentEntitySourceFileKind = %q, want %q", got, SourceFileKindConfig)
	}
	if got := NormalizePreparseIdentityDropReason("unknown_reason"); got != PreparseDropOther {
		t.Fatalf("NormalizePreparseIdentityDropReason = %q, want %q", got, PreparseDropOther)
	}
}
