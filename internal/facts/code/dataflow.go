// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package code

const (
	// DataflowScannedFactKind marks one scope generation in which the value-flow gate ran.
	DataflowScannedFactKind = "code_dataflow_scanned"
	// DataflowFunctionFactKind identifies one parser-emitted function-level dataflow record.
	DataflowFunctionFactKind = "code_dataflow_function"
	// TaintEvidenceFactKind identifies one intraprocedural value-flow taint finding.
	TaintEvidenceFactKind = "code_taint_evidence"
	// InterprocEvidenceFactKind identifies one cross-function value-flow finding.
	InterprocEvidenceFactKind = "code_interproc_evidence"
	// FunctionSummaryFactKind identifies one function-level value-flow summary record.
	FunctionSummaryFactKind = "code_function_summary"
	// FunctionSourceFactKind identifies one function-level param taint source record.
	FunctionSourceFactKind = "code_function_source"
)
