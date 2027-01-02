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

## Shared Dependencies & Anti-Duplication (eshu-sdk & eshu-parser)

- **Current shared modules in `go.mod`:** `github.com/eshu-hq/eshu-parser`, `github.com/eshu-hq/eshu-sdk/collector`, `github.com/eshu-hq/eshu-sdk/factschema`, `github.com/eshu-hq/eshu-sdk/otel`, `github.com/eshu-hq/eshu-sdk/parsercontract`, `github.com/eshu-hq/eshu-sdk/runtimecontract` (indirect: `github.com/eshu-hq/eshu-sdk/terraformschema`).
- **Pull as needed — never add unused deps, never reinvent:** only add a module to `go.mod` when this repository actually needs that capability, and consume the canonical module instead of writing local substitutes:
  - OpenTelemetry, Prometheus, W3C trace propagation, canonical stderr JSON logs (sanitized OTEL SDK errors): `github.com/eshu-hq/eshu-sdk/otel` (`BootstrapService`, `BootstrapCollector`)
  - Collector stdio protocol, `cli`, `result`, paging, streaming, scope cursors, SSRF HTTP transport, URL/value redaction, conformance: `github.com/eshu-hq/eshu-sdk/collector` (and `eshu-sdk/collectorpack` for declarative HTTP packs)
  - Typed fact payloads, JSON Schemas, `StableID`, `docfacts`, fixtures: `github.com/eshu-hq/eshu-sdk/factschema`
  - Shared runtime/auth, truth, scope, query contracts, telemetry constants, `redact`, `exactdeadcode`: `github.com/eshu-hq/eshu-sdk/runtimecontract`
  - `{data, truth, error}` wire envelopes, `httpwire.EnvelopeMIME`, `resultshape`, `codegraph` DTOs: `github.com/eshu-hq/eshu-sdk/wirecontract` (never deprecated `eshu-sdk/apicontract`)
  - Pure-Go analysis engines (`cfg`, `taint`, `summary`, `valueflow`), fingerprints, TOML/manifest/Terraform classifiers & provider schemas: `github.com/eshu-hq/eshu-sdk/parsercontract`, `github.com/eshu-hq/eshu-sdk/terraformschema`
  - Full tree-sitter/HCL/IaC/Dockerfile/lockfile/SCIP parsing (requires CGO): `github.com/eshu-hq/eshu-parser`
  - Rule packs, extension registry index, alpha reducer plugins, `workflow.v1` protocol: `eshu-sdk/rulepack`, `eshu-sdk/registry`, `eshu-sdk/reducer`, `eshu-sdk/workflowv1`
- **Repo boundaries & enforcement:** Consumes `github.com/eshu-hq/eshu-parser` (`CGO_ENABLED=1`) for repository AST/IaC/lockfile parsing; never import `github.com/tree-sitter/*` or `go-sitter-forest` grammars directly or construct OTEL SDK providers outside `eshu-sdk/otel`. Pulling any unlisted `eshu-sdk/*` module also requires updating this repo's existing import allowlist test where present; `github.com/eshu-hq/eshu-mcp/localmcp` is outside standalone collector/service boundaries. Enforced mechanically by `shared_deps_boundary_test.go` (non-test Go files only; stdlib AST check banning deprecated `eshu-sdk/apicontract`, direct `go.opentelemetry.io/otel/exporters/*` or `sdk{metric,trace}.New*Provider` setup outside `eshu-sdk/otel`, and direct `tree-sitter` / `go-sitter-forest` imports outside `eshu-parser`).
