# Agent rules — eshu-collector-git

Scope: the Git satellite collector (`cmd/eshu-collector-git-satellite`) and
its `internal/` packages. It reads one `collector-sdk/v1alpha4` request on
stdin, streams NDJSON fact frames to stdout, and exits.

## Hard boundaries

- stdout carries protocol frames only. Logs go to stderr through the
  canonical `telemetrycontract` logger wired in
  `cmd/eshu-collector-git-satellite/collect_telemetry.go`.
- Credentials arrive only via stdin `Request.Config`. Never read them from
  argv or the environment, never log them, and never place them in metric
  labels, span attributes, or terminal metadata. Git diagnostics must pass
  through credential redaction (see `internal/repo/git/deadline`).
- No database drivers and no Eshu core module imports; the boundary tests in
  `depguard_test.go` enforce this. Never add a `replace` directive to
  `go.mod` — consume published `eshu-sdk` modules only.
- Keep every `.go` file at or under 500 lines and every directory at or
  under 40 non-test `.go` files.
- Every non-test Go package has a `doc.go`. Source files carry
  `SPDX-License-Identifier: MIT` headers.

## Telemetry

- Per-request telemetry bootstraps through `eshu-sdk/otel.BootstrapCollector`
  inside the stream handler (the decoded request, with its W3C
  `TraceContext`, only exists there). Metrics register on the bootstrapped
  meter and relay via terminal-frame `Telemetry`; spans export via bounded
  OTLP when configured.
- Register new metrics in `internal/telemetry/instruments.go` (or the owning
  package, like `internal/tfstate`), document them in
  `docs/reference/telemetry.md`, and keep names under the manifest
  `metricsPrefix`. `TestManifestTelemetryPrefixAndDocsCoverAllMetrics`
  enforces prefix and doc coverage.
- Never discard instrument-registration errors.

## Workflow

- Read the entry point and call chain before editing a handler or leaf
  package; prove changes with a test that fails on the old behavior first.
- Regenerate generated artifacts through their generators only; never edit
  generated output by hand.
- Run `make pre-push` (and `make race` for concurrency-adjacent changes)
  before declaring work done. `go mod tidy` must be clean.
- Keep commits free of tooling attribution and of any tracker or
  organization-private identifiers in code, docs, or comments.
