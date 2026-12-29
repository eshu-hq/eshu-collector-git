# Telemetry reference

The satellite is a short-lived `--sdk-stdio` collector. It bootstraps
canonical OpenTelemetry per request with
`github.com/eshu-hq/eshu-sdk/otel.BootstrapCollector`
(`cmd/eshu-collector-git-satellite/collect_telemetry.go`) and exports
telemetry two ways at once (hybrid export):

| Signal | Path | Notes |
| --- | --- | --- |
| Metrics | In-process `sdkmetric.ManualReader` snapshot serialized into the closing terminal frame as `collector.Result.Telemetry` (`stream.Terminal.Telemetry`) | Bounded, low-cardinality deltas; the host replays them cumulatively. Always on. |
| Traces | OTLP span export | Only when an OTLP endpoint is configured. Flush is bounded (default 500 ms) and non-fatal: exporter failure never fails collection. |
| Logs | Canonical JSON on **stderr** | stdout carries only `collector-sdk/v1alpha4` NDJSON frames and stays byte-pure. |

Bootstrap happens inside the stream handler because only there is the
decoded `collector.Request` — and its W3C trace context — available.
Instrument registration errors are propagated: a failed registration fails
the collect attempt rather than silently running uninstrumented.

## Trace propagation

`BootstrapCollector` extracts W3C Trace Context in this order:

1. `Request.TraceContext` (`traceparent` / `tracestate`) sent by the host on
   `collector-sdk/v1alpha4` requests.
2. The `TRACEPARENT` / `TRACESTATE` process environment variables.

All spans below become children of that host context, and canonical log
records emitted inside a span carry its `trace_id` / `span_id`.

## Spans

| Span | Where | Purpose |
| --- | --- | --- |
| `git.satellite.collect` | `internal/satellite` handler root | One collection claim: workspace prep, snapshot, fact streaming. |
| `collector.snapshot_stage` | `internal/repo/git` snapshot pipeline | One snapshot stage (discovery, pre-scan, parse, materialize, …); the stage name rides on attributes. |
| `tfstate.discovery.resolve` | `internal/tfstate.DiscoveryResolver` | Terraform-state candidate resolution from seeds and graph backend facts. |
| `git.resolve_cache.lookup` | `internal/repo/git/resolve` cache | One DNS lookup feeding the `curloptResolve` address pin cache. |

Failed network git attempts additionally add a `git.command_retry` span
event when a retry starts.

## Metrics

All 39 families share the `eshu_dp_` data-plane prefix declared as
`spec.telemetry.metricsPrefix` in `manifest.yaml`. Labels are bounded and
low-cardinality (`operation`, `host`, `failure_class`, `outcome`, `result`,
`reason`, `source`, `stage`, `status`, …); repository identifiers never
appear as metric labels.

### Snapshot, parse, and emission

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_collector_snapshot_stage_duration_seconds` | histogram | Per-stage git-collector snapshot duration |
| `eshu_dp_repo_snapshot_duration_seconds` | histogram | Per-repository snapshot duration |
| `eshu_dp_repos_snapshotted_total` | counter | Total repositories snapshotted by status |
| `eshu_dp_file_parse_duration_seconds` | histogram | Per-file parse duration |
| `eshu_dp_file_prescan_duration_seconds` | histogram | Per-file pre_scan duration |
| `eshu_dp_files_parsed_total` | counter | Total files parsed by status |
| `eshu_dp_discovery_dirs_skipped_total` | counter | Directories pruned during file discovery |
| `eshu_dp_discovery_files_skipped_total` | counter | Files skipped during file discovery |
| `eshu_dp_fact_emit_duration_seconds` | histogram | Fact emission duration |
| `eshu_dp_facts_emitted_total` | counter | Total facts emitted by collector |
| `eshu_dp_repository_basename_collision_total` | counter | Number of discovered repository paths whose basename collides |

### Content policy and preparse

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_collector_content_store_files_total` | counter | Files the git collector applied a non-store content-store policy to |
| `eshu_dp_collector_content_body_withheld_total` | counter | Content bodies withheld (metadata-only downgrade) by bounded reason |
| `eshu_dp_collector_reconcile_parse_skip_decisions_total` | counter | Pre-parse skip decisions of forced git reconciles by outcome |
| `eshu_dp_collector_preparse_identity_dropped_total` | counter | Git snapshots and fact streams that kept the pre-parse identity off a generation |

### Code intelligence (SCIP, fingerprints, CloudFormation)

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_code_fingerprint_duration_seconds` | histogram | Per-file function fingerprinting time |
| `eshu_dp_code_fingerprint_entities_total` | counter | Total function entities fingerprinted or skipped |
| `eshu_dp_cloudformation_position_fallback_total` | counter | Total CloudFormation entities with degraded position fallback |
| `eshu_dp_scip_snapshot_attempts_total` | counter | Total SCIP snapshot attempts by selected language and result |
| `eshu_dp_scip_process_wait_seconds` | histogram | Time spent waiting for a SCIP process slot |
| `eshu_dp_collector_scip_artifacts_ingested_total` | counter | Total prebuilt SCIP artifacts ingested by source |
| `eshu_dp_collector_scip_artifacts_skipped_total` | counter | Total prebuilt SCIP artifacts skipped by reason |
| `eshu_dp_collector_scip_edges_emitted_total` | counter | Total exact edges emitted from prebuilt SCIP artifacts by edge kind |

### Git transport (sync, deadlines, retries, resolve cache)

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_git_repo_sync_failures_total` | counter | Total per-repository git sync operations that failed |
| `eshu_dp_git_command_deadline_exceeded_total` | counter | Total git commands killed at their per-command deadline |
| `eshu_dp_git_command_attempts_total` | counter | Total attempts of network git commands |
| `eshu_dp_git_command_attempt_duration_seconds` | histogram | Wall time of each network git command attempt |
| `eshu_dp_git_command_retries_total` | counter | Total retries of network git commands |
| `eshu_dp_git_command_retry_budget_exhausted_total` | counter | Total retryable git failures not retried due to budget |
| `eshu_dp_git_resolve_cache_lookups_total` | counter | Total Go-resolver lookups for curloptResolve cache |
| `eshu_dp_git_resolve_cache_lookup_duration_seconds` | histogram | Wall time of each git resolve cache lookup |
| `eshu_dp_git_resolve_cache_refresh_requests_total` | counter | Total address-refresh requests to the git resolve cache |
| `eshu_dp_git_resolve_cache_fallback_total` | counter | Total network git commands that ran without curloptResolve pin |

### Documentation truth (doctruth)

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_documentation_entity_mentions_extracted_total` | counter | Total documentation entity mentions extracted |
| `eshu_dp_documentation_claim_candidates_extracted_total` | counter | Total documentation claim candidates extracted |
| `eshu_dp_documentation_claim_candidates_suppressed_total` | counter | Total documentation claim candidates suppressed |
| `eshu_dp_documentation_drift_findings_total` | counter | Total documentation drift findings generated |
| `eshu_dp_documentation_drift_generation_duration_seconds` | histogram | Duration of documentation drift finding generation |

### Terraform state discovery

| Metric | Type | Meaning |
| --- | --- | --- |
| `eshu_dp_tfstate_discovery_candidates_total` | counter | Total Terraform state discovery candidates resolved by source (`seed`, `graph`) |

This counter is registered on the bootstrapped meter at collect start. Its
recorder is `internal/tfstate.DiscoveryResolver`, which callers construct
with `tfstate.NewDiscoveryMetrics(meter)`; deltas recorded through such a
meter relay through the same `Result.Telemetry` snapshot.

`TestManifestTelemetryPrefixAndDocsCoverAllMetrics` (repo root) fails if a
registered family loses the manifest prefix or disappears from this file.

## Logs

Logs use the canonical `telemetrycontract.NewLogger` (via
`CollectorRuntime.Logger`) and go to **stderr** as one JSON object per line.
Records carry `timestamp` (RFC3339Nano, UTC), `severity_text`,
`message`, `service_name` (`eshu-collector-git`),
`service_namespace` (`eshu`), `component` (`collector`), `runtime_role`
(`collector`), plus `trace_id`, `span_id`, and `severity_number` when a
span is active. Nothing
but NDJSON protocol frames is ever written to stdout.

## Environment variables

| Variable | Effect |
| --- | --- |
| `TRACEPARENT`, `TRACESTATE` | W3C trace context fallback when the request carries none |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Enables OTLP span export to this endpoint; unset means spans stay in-process (metrics and logs are unaffected) |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | `grpc` or `http/protobuf` |
| `OTEL_EXPORTER_OTLP_INSECURE` | Disables TLS for bare `host:port` OTLP endpoints when set to `true` (case-insensitive) |

OTLP shutdown is bounded (default 500 ms) and non-fatal: a slow or dead
collector endpoint delays process exit by at most the timeout and never
changes the collection result.

## Redaction guarantees

- Credentials arrive only via stdin `Request.Config` and are never logged,
  never placed in span attributes, and never echoed in terminal metadata.
- Git failure diagnostics pass through
  `internal/repo/git/deadline.firstErrorLine`, which scrubs URL userinfo,
  sensitive query parameters, bearer tokens, and credential key/value
  assignments — for both git stderr text and the wrapped-error fallback —
  before the line reaches a log record or the `git.command_retry` span
  event. Scrubbing reuses the shared SDK rules
  (`collector/urlredact.SanitizeURL`, `collector.IsSensitiveKeyName`) and
  fails closed: an unsanitizable credential-bearing URL collapses to a
  marker.
- Metric labels and telemetry attribute values are bounded vocabularies; no
  repository path, remote URL, or credential material is admitted.
