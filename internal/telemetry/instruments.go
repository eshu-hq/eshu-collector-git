// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

import (
	"fmt"

	"go.opentelemetry.io/otel/metric"
)

// Instruments holds the OpenTelemetry metric instruments emitted by the Git
// collector satellite. Nil fields are tolerated by all callers.
type Instruments struct {
	ContentStorePolicyFiles              metric.Int64Counter
	ContentBodyWithheld                  metric.Int64Counter
	ReconcileParseSkipDecisions          metric.Int64Counter
	PreparseIdentityDropped              metric.Int64Counter
	DiscoveryDirsSkipped                 metric.Int64Counter
	DiscoveryFilesSkipped                metric.Int64Counter
	CollectorSnapshotStageDuration       metric.Float64Histogram
	FileParseDuration                    metric.Float64Histogram
	FilePreScanDuration                  metric.Float64Histogram
	FilesParsed                          metric.Int64Counter
	CodeFingerprintEntities              metric.Int64Counter
	CodeFingerprintDuration              metric.Float64Histogram
	CloudFormationPositionFallbacks      metric.Int64Counter
	SCIPSnapshotAttempts                 metric.Int64Counter
	SCIPArtifactsIngested                metric.Int64Counter
	SCIPArtifactsSkipped                 metric.Int64Counter
	SCIPEdgesEmitted                     metric.Int64Counter
	SCIPProcessWaitDuration              metric.Float64Histogram
	GitRepoSyncFailures                  metric.Int64Counter
	GitCommandDeadlineExceeded           metric.Int64Counter
	GitCommandAttempts                   metric.Int64Counter
	GitCommandRetries                    metric.Int64Counter
	GitCommandRetryBudgetExhausted       metric.Int64Counter
	GitCommandAttemptDuration            metric.Float64Histogram
	GitResolveCacheLookups               metric.Int64Counter
	GitResolveCacheRefreshRequests       metric.Int64Counter
	GitResolveCacheFallback              metric.Int64Counter
	GitResolveCacheLookupDuration        metric.Float64Histogram
	RepositoryBasenameCollision          metric.Int64Counter
	DocumentationEntityMentions          metric.Int64Counter
	DocumentationClaimCandidates         metric.Int64Counter
	DocumentationClaimsSuppressed        metric.Int64Counter
	DocumentationDriftFindings           metric.Int64Counter
	DocumentationDriftGenerationDuration metric.Float64Histogram
	FactsEmitted                         metric.Int64Counter
	FactEmitDuration                     metric.Float64Histogram
	ReposSnapshotted                     metric.Int64Counter
	RepoSnapshotDuration                 metric.Float64Histogram
}

// NewInstruments registers all satellite-owned Git collector metrics on meter.
func NewInstruments(meter metric.Meter) (*Instruments, error) {
	if meter == nil {
		return nil, fmt.Errorf("telemetry: meter is required")
	}
	inst := &Instruments{}
	var err error

	counters := []struct {
		target *metric.Int64Counter
		name   string
		desc   string
	}{
		{&inst.ContentStorePolicyFiles, "eshu_dp_collector_content_store_files_total", "Files the git collector applied a non-store content-store policy to"},
		{&inst.ContentBodyWithheld, "eshu_dp_collector_content_body_withheld_total", "Content bodies withheld (metadata-only downgrade) by bounded reason"},
		{&inst.ReconcileParseSkipDecisions, "eshu_dp_collector_reconcile_parse_skip_decisions_total", "Pre-parse skip decisions of forced git reconciles by outcome"},
		{&inst.PreparseIdentityDropped, "eshu_dp_collector_preparse_identity_dropped_total", "Git snapshots and fact streams that kept the pre-parse identity off a generation"},
		{&inst.DiscoveryDirsSkipped, "eshu_dp_discovery_dirs_skipped_total", "Directories pruned during file discovery"},
		{&inst.DiscoveryFilesSkipped, "eshu_dp_discovery_files_skipped_total", "Files skipped during file discovery"},
		{&inst.FilesParsed, "eshu_dp_files_parsed_total", "Total files parsed by status"},
		{&inst.CodeFingerprintEntities, "eshu_dp_code_fingerprint_entities_total", "Total function entities fingerprinted or skipped"},
		{&inst.CloudFormationPositionFallbacks, "eshu_dp_cloudformation_position_fallback_total", "Total CloudFormation entities with degraded position fallback"},
		{&inst.SCIPSnapshotAttempts, "eshu_dp_scip_snapshot_attempts_total", "Total SCIP snapshot attempts by selected language and result"},
		{&inst.SCIPArtifactsIngested, "eshu_dp_collector_scip_artifacts_ingested_total", "Total prebuilt SCIP artifacts ingested by source"},
		{&inst.SCIPArtifactsSkipped, "eshu_dp_collector_scip_artifacts_skipped_total", "Total prebuilt SCIP artifacts skipped by reason"},
		{&inst.SCIPEdgesEmitted, "eshu_dp_collector_scip_edges_emitted_total", "Total exact edges emitted from prebuilt SCIP artifacts by edge kind"},
		{&inst.GitRepoSyncFailures, "eshu_dp_git_repo_sync_failures_total", "Total per-repository git sync operations that failed"},
		{&inst.GitCommandDeadlineExceeded, "eshu_dp_git_command_deadline_exceeded_total", "Total git commands killed at their per-command deadline"},
		{&inst.GitCommandAttempts, "eshu_dp_git_command_attempts_total", "Total attempts of network git commands"},
		{&inst.GitCommandRetries, "eshu_dp_git_command_retries_total", "Total retries of network git commands"},
		{&inst.GitCommandRetryBudgetExhausted, "eshu_dp_git_command_retry_budget_exhausted_total", "Total retryable git failures not retried due to budget"},
		{&inst.GitResolveCacheLookups, "eshu_dp_git_resolve_cache_lookups_total", "Total Go-resolver lookups for curloptResolve cache"},
		{&inst.GitResolveCacheRefreshRequests, "eshu_dp_git_resolve_cache_refresh_requests_total", "Total address-refresh requests to the git resolve cache"},
		{&inst.GitResolveCacheFallback, "eshu_dp_git_resolve_cache_fallback_total", "Total network git commands that ran without curloptResolve pin"},
		{&inst.RepositoryBasenameCollision, "eshu_dp_repository_basename_collision_total", "Number of discovered repository paths whose basename collides"},
		{&inst.DocumentationEntityMentions, "eshu_dp_documentation_entity_mentions_extracted_total", "Total documentation entity mentions extracted"},
		{&inst.DocumentationClaimCandidates, "eshu_dp_documentation_claim_candidates_extracted_total", "Total documentation claim candidates extracted"},
		{&inst.DocumentationClaimsSuppressed, "eshu_dp_documentation_claim_candidates_suppressed_total", "Total documentation claim candidates suppressed"},
		{&inst.DocumentationDriftFindings, "eshu_dp_documentation_drift_findings_total", "Total documentation drift findings generated"},
		{&inst.FactsEmitted, "eshu_dp_facts_emitted_total", "Total facts emitted by collector"},
		{&inst.ReposSnapshotted, "eshu_dp_repos_snapshotted_total", "Total repositories snapshotted by status"},
	}
	for _, spec := range counters {
		*spec.target, err = meter.Int64Counter(spec.name, metric.WithDescription(spec.desc))
		if err != nil {
			return nil, fmt.Errorf("register %s: %w", spec.name, err)
		}
	}

	histograms := []struct {
		target *metric.Float64Histogram
		name   string
		desc   string
	}{
		{&inst.CollectorSnapshotStageDuration, "eshu_dp_collector_snapshot_stage_duration_seconds", "Per-stage git-collector snapshot duration"},
		{&inst.FileParseDuration, "eshu_dp_file_parse_duration_seconds", "Per-file parse duration"},
		{&inst.FilePreScanDuration, "eshu_dp_file_prescan_duration_seconds", "Per-file pre_scan duration"},
		{&inst.CodeFingerprintDuration, "eshu_dp_code_fingerprint_duration_seconds", "Per-file function fingerprinting time"},
		{&inst.SCIPProcessWaitDuration, "eshu_dp_scip_process_wait_seconds", "Time spent waiting for a SCIP process slot"},
		{&inst.GitCommandAttemptDuration, "eshu_dp_git_command_attempt_duration_seconds", "Wall time of each network git command attempt"},
		{&inst.GitResolveCacheLookupDuration, "eshu_dp_git_resolve_cache_lookup_duration_seconds", "Wall time of each git resolve cache lookup"},
		{&inst.DocumentationDriftGenerationDuration, "eshu_dp_documentation_drift_generation_duration_seconds", "Duration of documentation drift finding generation"},
		{&inst.FactEmitDuration, "eshu_dp_fact_emit_duration_seconds", "Fact emission duration"},
		{&inst.RepoSnapshotDuration, "eshu_dp_repo_snapshot_duration_seconds", "Per-repository snapshot duration"},
	}
	for _, spec := range histograms {
		*spec.target, err = meter.Float64Histogram(spec.name, metric.WithDescription(spec.desc), metric.WithUnit("s"))
		if err != nil {
			return nil, fmt.Errorf("register %s: %w", spec.name, err)
		}
	}
	return inst, nil
}
