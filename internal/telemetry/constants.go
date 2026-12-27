// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"go.opentelemetry.io/otel/attribute"

	sdktelemetry "github.com/eshu-hq/eshu-sdk/runtimecontract/telemetrycontract"
)

// Re-exported structured logging helpers from eshu-sdk/runtimecontract.
type Bootstrap = sdktelemetry.Bootstrap

var (
	NewBootstrap        = sdktelemetry.NewBootstrap
	NewLogger           = sdktelemetry.NewLogger
	NewLoggerWithWriter = sdktelemetry.NewLoggerWithWriter
	PhaseAttr           = sdktelemetry.PhaseAttr
	FailureClassAttr    = sdktelemetry.FailureClassAttr
	EventAttr           = sdktelemetry.EventAttr
)

// Re-exported telemetry contract constants from eshu-sdk/runtimecontract.
const (
	LogKeyScopeID      = sdktelemetry.LogKeyScopeID
	LogKeyScopeKind    = sdktelemetry.LogKeyScopeKind
	LogKeySourceSystem = sdktelemetry.LogKeySourceSystem
	LogKeyGenerationID = sdktelemetry.LogKeyGenerationID

	MetricDimensionOperation             = sdktelemetry.MetricDimensionOperation
	MetricDimensionHost                  = sdktelemetry.MetricDimensionHost
	MetricDimensionFailureClass          = sdktelemetry.MetricDimensionFailureClass
	MetricDimensionOutcome               = sdktelemetry.MetricDimensionOutcome
	MetricDimensionScope                 = sdktelemetry.MetricDimensionScope
	MetricDimensionReason                = sdktelemetry.MetricDimensionReason
	MetricDimensionResult                = sdktelemetry.MetricDimensionResult
	MetricDimensionSkipReason            = sdktelemetry.MetricDimensionSkipReason
	MetricDimensionCloudFormationSection = "section"
	MetricDimensionSourceFileKind        = "source_file_kind"
	MetricDimensionEdgeKind              = "edge_kind"

	GitRetryScopeSweep = sdktelemetry.GitRetryScopeSweep

	SnapshotStageDiscovery                = sdktelemetry.SnapshotStageDiscovery
	SnapshotStagePreScan                  = sdktelemetry.SnapshotStagePreScan
	SnapshotStageGoPackageSemanticPreScan = sdktelemetry.SnapshotStageGoPackageSemanticPreScan
	SnapshotStageParse                    = sdktelemetry.SnapshotStageParse
	SnapshotStageMaterialize              = sdktelemetry.SnapshotStageMaterialize
	SnapshotStageValueFlowEvidence        = sdktelemetry.SnapshotStageValueFlowEvidence
	SnapshotStagePrebuiltSCIP             = "prebuilt_scip"
	SnapshotStageGoTypes                  = "go_types"

	SpanCollectorSnapshotStage         = sdktelemetry.SpanCollectorSnapshotStage
	SpanTerraformStateDiscoveryResolve = sdktelemetry.SpanTerraformStateDiscoveryResolve

	PhaseDiscovery  = "discovery"
	PhaseParsing    = "parsing"
	PhaseEmission   = "emission"
	PhaseProjection = "projection"
)

// AttrCollectorKind returns a collector_kind OTel attribute.
func AttrCollectorKind(v string) attribute.KeyValue {
	return attribute.String("collector_kind", v)
}

// AttrStage returns a stage OTel attribute.
func AttrStage(v string) attribute.KeyValue {
	return attribute.String("stage", v)
}

// AttrSkipReason returns a skip_reason OTel attribute.
func AttrSkipReason(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSkipReason, v)
}

// AttrLanguage returns a language OTel attribute.
func AttrLanguage(v string) attribute.KeyValue {
	return attribute.String("language", v)
}

// AttrOutcome returns an outcome OTel attribute.
func AttrOutcome(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionOutcome, v)
}

// AttrReason returns a reason OTel attribute.
func AttrReason(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionReason, v)
}

// AttrResult returns a result OTel attribute.
func AttrResult(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionResult, v)
}

// AttrSource returns a source OTel attribute.
func AttrSource(v string) attribute.KeyValue {
	return attribute.String("source", v)
}

// AttrSourceSystem returns a source_system OTel attribute.
func AttrSourceSystem(v string) attribute.KeyValue {
	return attribute.String(LogKeySourceSystem, v)
}

// AttrSourceFileKind returns a source_file_kind OTel attribute.
func AttrSourceFileKind(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionSourceFileKind, v)
}

// AttrEdgeKind returns an edge_kind OTel attribute.
func AttrEdgeKind(v string) attribute.KeyValue {
	return attribute.String(MetricDimensionEdgeKind, v)
}
