// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

// PreparseIdentityDropReason is the closed `reason` label of
// eshu_dp_collector_preparse_identity_dropped_total.
type PreparseIdentityDropReason string

const (
	PreparseDropSCIPBinaryUnavailable PreparseIdentityDropReason = "scip_binary_unavailable"
	PreparseDropSCIPIndexerFailed     PreparseIdentityDropReason = "scip_indexer_failed"
	PreparseDropSCIPParseFailed       PreparseIdentityDropReason = "scip_parse_failed"
	PreparseDropFileReadFailed        PreparseIdentityDropReason = "file_read_failed"
	PreparseDropDocsReadFailed        PreparseIdentityDropReason = "docs_read_failed"
	PreparseDropCodeownersReadFailed  PreparseIdentityDropReason = "codeowners_read_failed"
	PreparseDropWorkflowDigestFailed  PreparseIdentityDropReason = "workflow_digest_failed"
	PreparseDropContentReadFailed     PreparseIdentityDropReason = "content_read_failed"
	PreparseDropWorkflowReadFailed    PreparseIdentityDropReason = "workflow_read_failed" // #nosec G101 -- metric label value, not a credential
	PreparseDropDocsBodyReadFailed    PreparseIdentityDropReason = "docs_body_read_failed"
	PreparseDropOther                 PreparseIdentityDropReason = "other"
)

// PreparseIdentityDropReasons returns the closed reason set in a stable order.
func PreparseIdentityDropReasons() []PreparseIdentityDropReason {
	return []PreparseIdentityDropReason{
		PreparseDropSCIPBinaryUnavailable, PreparseDropSCIPIndexerFailed, PreparseDropSCIPParseFailed,
		PreparseDropFileReadFailed, PreparseDropDocsReadFailed, PreparseDropCodeownersReadFailed,
		PreparseDropWorkflowDigestFailed, PreparseDropContentReadFailed, PreparseDropWorkflowReadFailed,
		PreparseDropDocsBodyReadFailed,
	}
}

// NormalizePreparseIdentityDropReason returns reason when it is in the closed
// set and PreparseDropOther otherwise.
func NormalizePreparseIdentityDropReason(reason PreparseIdentityDropReason) PreparseIdentityDropReason {
	for _, known := range PreparseIdentityDropReasons() {
		if reason == known {
			return reason
		}
	}
	return PreparseDropOther
}
