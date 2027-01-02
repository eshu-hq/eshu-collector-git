# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.3.7] - 2027-01-01

### Changed

- Bump `eshu-parser` to `v0.5.0` so `file` facts carry its new structured `parsed_file_data` buckets: `terraform_repo_references`, `terraform_runtime_service_modules`, and `terraform_iam_ssm_config_reads` for Terraform, `tfvars_scalar_values` for `.tfvars`, `docker_compose_services`, `github_actions_references`, `crossplane_packages`, `salt_gitfs_remotes`, and `config_params` for YAML, `ansible_role_references` and `ansible_metadata` for Ansible, and `shared_library_references` plus `github_repositories` for Jenkinsfiles. The collector forwards `parsed_file_data` aside from its standard transforms (stripping private `*_runtime_evidence` transport keys, governing `source` and entity snippet `source` on content-store-policy paths, zeroing `fingerprint_stats.micros_total`, blanking `source` on `-max-frame-bytes` downgrade, attaching `function_calls_scip` and resolution metadata stamps from exact-resolution passes including default-on `go/types` and prebuilt SCIP discovery, annotating entity `uid` values, and enriching `crossplane_compositions` rows with KCL resolution metadata); a new end-to-end test proves each of these buckets, plus the ArgoCD, Helm, and Kustomize buckets, reaches emitted `file` facts while skeleton-redacting `.tfvars` bodies and blocking secret-shaped or unallowlisted `.tfvars` values.

## [0.3.6] - 2027-01-01

### Changed

- Split the single comma-joined `linux/amd64,linux/arm64` manifest artifact into one `spec.artifacts` entry per platform, declare `spec.consumerContracts.reducer.phases` for the reducer phases fed by the emitted fact kinds, and raise `spec.compatibleCore` to `>=0.1.1 <0.2.0` for registry readiness (`eshu-hq/eshu#13817`).
- Because `manifest.yaml` now declares one `spec.artifacts` entry per platform (`linux/amd64` and `linux/arm64`), `seed --image-ref` and `COLLECTOR_IMAGE_REF` now fail closed with `seed.ErrManifestImage` (exit 1) instead of stamping a single image line. Operators seeding this collector should omit `--image-ref` and `COLLECTOR_IMAGE_REF` so `seed --dest` installs the embedded per-platform manifest unchanged.

## [0.3.5] - 2026-12-29

### Fixed

- Extend the `-max-frame-bytes` metadata-only downgrade to `file` facts whose parser echoes whole-file source in `parsed_file_data.source` (such as JSON, YAML, and HCL parsers), blanking only `parsed_file_data.source` while preserving all other parsed buckets and without mutating input payload maps (#20).

## [0.3.4] - 2026-12-29

### Fixed

- Downgrade a `content` fact whose `content_body` exceeds the `-max-frame-bytes` NDJSON frame limit to metadata-only (`content_body: ""`, all other keys preserved) instead of failing the whole generation with a missing-terminal EOF (#20). Withheld bodies increment `eshu_dp_collector_content_body_withheld_total{reason="frame_limit"}`; an oversized non-`content` fact logs the failure class (`failure_class="frame_too_large"`) and emits a failure status frame (closing with a `terminal` frame when no facts have been emitted yet). Raising `-max-frame-bytes` later does not re-emit withheld bodies for repositories that preparse-skip until a re-parse occurs.

## [0.3.3] - 2026-12-28

### Changed

- Bump `eshu-parser` to `v0.3.0` to extract Crossplane Pipeline-mode Composition resources: `function-patch-and-transform` resource lists, inline `function-kcl` sources, and `function-go-templating` templates now yield composed resources instead of an empty `resource_count` (`eshu-parser#11`).

## [0.3.2] - 2026-12-28

### Changed

- Bump `eshu-parser` to `v0.2.1` to preserve 3-part `DB.SCHEMA.OBJECT` SQL identifiers across DDL/DML (`eshu-parser#9`), preserve Python nested `def` `enclosing_function` scope and `self.<attr>` receiver inference (`eshu-parser#10`), and preserve C# dotted `full_name` and receiver type inference (`eshu-parser#10`).

## [0.3.1] - 2026-12-27

### Changed

- Emit `codeprovenance.MethodCompilerTypeCheck` (from `eshu-sdk/runtimecontract v0.2.0`) on pure-Go `go/types` exact resolution calls so core reducer provenance distinguishes compiler type-check resolution from SCIP and heuristic call sites (#15).

## [0.3.0] - 2026-12-27

### Changed

- Bump `eshu-parser` to `v0.2.0` (transitive `eshu-sdk/terraformschema v0.1.0`) for full OpenTofu/HCL parity: `.tofu`, `.tofu.json`, and `.tf.json` files are discovered and parsed end to end, and `ephemeral` resources, write-only `_wo` and schema-backed sensitive redaction, OpenTofu `encryption {}`, `lifecycle { enabled = ... }`, structured resource attributes, and modern backends (`s3` `use_lockfile`, `gcs`, `azurerm`, `remote`, `cloud`) flow into emitted `file` facts (#8).
- Wire `gcs` (`gs://<bucket>/<object>`), `azurerm` (`azurerm://<storage_account_name>/<container_name>/<key>`), and `remote`/`cloud` (`tfe://<hostname>/<organization>/<workspace>`) backend candidate derivation, seeds, filters, and Terragrunt resolution in `internal/tfstate`, matching `eshu-collector-terraform-state v0.2.0` locators (#8).

## [0.2.1] - 2026-12-27

### Fixed

- Deduplicate `documentation_claim_candidate` envelopes by `ClaimCandidateStableID` inside `doctruth.Extractor.Extract` (keeping the first line occurrence) so claims repeated across lines in a Markdown section never emit conflicting duplicate stable keys with differing `claim_line` metadata.
- Deduplicate `content.EntityRecord` entries by `EntityID` inside `content/shape.Materialize` (keeping the first canonical occurrence) so line-independent collapsed manifest dependency IDs never emit conflicting duplicate `content_entity` stable keys with differing `start_line`/`end_line`.
- Route durable `file` fact emission in `internal/repo/git/fact_builder.go` through `ParserFileFactEnvelope` so all 12 parser-private `*_runtime_evidence` keys (including `cabal_runtime_evidence`) are stripped before emission (#9).

## [0.1.0] - 2026-12-26

### Added

- Extracted the Git repository satellite collector from Eshu core into a standalone Go module (`github.com/eshu-hq/eshu-collector-git`) pinned to `eshu-parser v0.1.0`, `eshu-sdk/collector v0.4.0`, `eshu-sdk/factschema v0.2.0`, `eshu-sdk/parsercontract v0.1.0`, and `eshu-sdk/runtimecontract v0.1.0`.
- Implemented the `eshu-collector-git-satellite` binary with `collect` (`--sdk-stdio` default alias) streaming `collector-sdk/v1alpha4` NDJSON frames, `version --json`, `content-policy`, `admission-table`, `record`, and `seed` subcommands.
- Added multi-arch (`linux/amd64`, `linux/arm64`) static CGO container build (`Dockerfile`) and signed/attested release workflow.
