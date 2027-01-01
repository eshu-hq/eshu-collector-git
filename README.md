# eshu-collector-git

> **New to Eshu?** Start at [eshu-hq/eshu](https://github.com/eshu-hq/eshu) ([Start Here](https://github.com/eshu-hq/eshu/blob/main/docs/public/start-here.md) · [Glossary](https://github.com/eshu-hq/eshu/blob/main/docs/public/glossary.md) · [Repository Map](https://github.com/eshu-hq/eshu/blob/main/REPOSITORIES.md)).

`eshu-collector-git` reads a Git repository, parses source code and
configuration files with [`eshu-parser`](https://github.com/eshu-hq/eshu-parser),
redacts sensitive file contents, and emits structured facts for
[Eshu](https://github.com/eshu-hq/eshu) — Eshu's self-hosted context graph. It
runs as a short-lived satellite binary that reads one JSON request on stdin,
streams [`collector-sdk/v1alpha4`](https://github.com/eshu-hq/eshu-sdk) NDJSON
fact frames to stdout, and exits. It never connects to Postgres or Neo4j.

## Quickstart

Build the binary and inspect its version and protocol contract:

```bash
CGO_CFLAGS="-O2 -g -std=gnu17" go build -o /tmp/eshu-collector-git-satellite ./cmd/eshu-collector-git-satellite
/tmp/eshu-collector-git-satellite version --json
```

Run a single `collect` pass against a local checkout (replace `/path/to/repo`
with a checked-out Git repository):

```bash
DEADLINE="$(date -u -d '+5 minutes' +%Y-%m-%dT%H:%M:%SZ)"
cat <<EOF | /tmp/eshu-collector-git-satellite collect
{
  "protocol_version": "collector-sdk/v1alpha4",
  "claim": {
    "component_id": "dev.eshu.collector.git",
    "instance_id": "local-dev",
    "collector_kind": "git",
    "source_system": "git",
    "scope": {"id": "scope:local", "kind": "repository"},
    "source_run_id": "run-local-1",
    "generation_id": "gen-local-1",
    "work_item_id": "wi-local-1",
    "fencing_token": "fence-1",
    "attempt": 1,
    "deadline": "${DEADLINE}",
    "config_handle": "cfg-local-1"
  },
  "contract": {"protocol_version": "collector-sdk/v1alpha4"},
  "config": {"repo_path": "/path/to/repo"}
}
EOF
```

## Architecture

```mermaid
flowchart LR
  Host["Eshu Host\n(collector-sdk/v1alpha4)"] -- "stdin: Request JSON\n(repo + optional cred)" --> Sat["eshu-collector-git-satellite"]
  Sat --> WS["workspace\n(clone / fetch / managed copy / delta)"]
  WS --> Disc["discovery + eshu-parser v0.4.0\n+ prebuilt .scip + pure-Go go/types + content-store redaction"]
  Disc --> FB["fact builder\n(code, docs, catalog, IaC, owners, submodules)"]
  FB -- "stdout: NDJSON frames\n(fact / status / terminal)" --> Host
```

## Least-Privilege Git Token Scopes

Credentials are accepted **only** via stdin `Request.Config` (never argv or ambient environment variables), are never logged, and are never echoed in `Terminal.Metadata` or errors.

| Provider | Minimum Scope | Purpose |
| --- | --- | --- |
| GitHub (Fine-grained PAT / App) | `contents: read` | Clone, fetch, and `ls-remote` refs |
| GitLab (Project / Group Token) | `read_repository` | Clone, fetch, and `ls-remote` refs |
| SSH Deploy Key | Read-only deploy key | Authenticated SSH clone/fetch |

## Subcommands

Binary: `/usr/local/bin/eshu-collector-git-satellite`

| Subcommand | Description |
| --- | --- |
| `collect` (`--sdk-stdio`) | Read one `collector-sdk/v1alpha4` request from stdin and stream NDJSON frames (`fact`, `status`, `terminal`) to stdout. |
| `version [--json]` | Print satellite version, pinned `eshu-parser` version, protocol version, and `content_policy_digest`. |
| `content-policy [--json]` | Print `parser.ContentStorePathPattern()` and its SHA-256 digest. |
| `admission-table [--check-file PATH]` | Emit `parser.AdmissionTableMarkdown(parser.DefaultRegistry())` or fail on drift against a committed doc. |
| `record (--tree DIR \| --file PATH)` | Record deterministic, canonical parser fixtures (with `source_sha256` and optional `{{REPO_ROOT}}` portability). |
| `seed --dest DIR [--image-ref REF]` | Install the collector binary and `manifest.yaml` for init-container seeding. `--image-ref` and `COLLECTOR_IMAGE_REF` fail closed (`seed.ErrManifestImage`) because the manifest pins one image per platform. |

## `Request.Config` Keys

`collect` accepts one source selector (`repo_path`, `remote_url`, or `filesystem_root`) plus optional collection controls in stdin `Request.Config`:

| Key | Semantics |
| --- | --- |
| `repo_path`, `git_tree_path` | Snapshot an already-prepared local checkout (no clone/copy). |
| `remote_url`, `ref`, `clone_depth` | Clone or fetch from a Git remote. Userinfo credentials embedded in `remote_url` are rejected; bearer/PAT tokens require `https://`. |
| `repos_dir` | Parent directory for persistent per-repository checkouts (`<repos_dir>/<repo-slug>`) and optional per-repository pre-scan caches (`<repos_dir>/.eshu-prescan-cache`). Never wiped as a root; pre-scan caching is disabled when `repos_dir` is unset. |
| `filesystem_root`, `managed_copy_dir` | Materialize a `.eshuignore`/`.gitignore`-filtered managed copy under `<managed_copy_dir>/.eshu-managed-copies/<slug>/<name>`. Refused if `managed_copy_dir` equals, encloses, or sits inside `filesystem_root`. |
| `credentials` (`username`, `token`, `ssh_private_key`, `ssh_known_hosts`) | Stdin-only authentication injected ephemerally per git invocation (never logged, never written to `.git/config`). |
| `delta_baseline_commit_sha`, `delta_union_base_commit_sha`, `delta_incremental`, `file_targets`, `deleted_relative_paths` | Delta snapshot targets and tombstones with automatic full-snapshot fallback. `delta_incremental` defaults to `false`; when `true` with git baselines, diffs `delta_baseline_commit_sha..HEAD` under the 50% cumulative valve over `delta_union_base_commit_sha..HEAD` and stamps `delta_incremental: true` on the repository fact. |
| `reconcile`, `reconcile_reason`, `max_skips`, `active_generation` | Pure preparse skip/stamp decision returning `unchanged` when content identity matches. |
| `parse_workers`, `emit_dataflow`, `scip_enabled`, `scip_languages`, `scip_artifact_paths`, `go_types_enabled`, `ignored_path_globs`, `preserved_path_globs` | Discovery, parser concurrency, SCIP CLI/artifact intake (`[]string`), pure-Go `go/types` toggle (tri-state, defaults to `true`), and dataflow options. |

## Oversized content bodies and the frame limit

Each NDJSON frame is bounded by `-max-frame-bytes` (default 16 MiB). When a
`content` fact's `content_body` or a `file` fact's echoed
`parsed_file_data.source` would exceed that budget — either because the raw
body is larger than the limit or because JSON escaping expands it past the
limit on the wire — the satellite deterministically downgrades that raw body
field to `""` while preserving every other key (`content_path`,
`content_digest`, `language`, `commit_sha`, `artifact_type`,
`template_dialect`, `iac_relevant`, `dockerfile_install_names`, parsed file
buckets, …) and emitting `content_entity` facts unchanged. The generation
still ends `complete`; the downgrade never sets `stream_dropped` and never
changes the preparse identity. Each withheld raw body increments
`eshu_dp_collector_content_body_withheld_total{reason="frame_limit"}` and is
logged (fact kind, path, and sizes only, never the body), capped at 10 entries
per generation plus one summary line.

Withheld bodies are not re-emitted later by raising `-max-frame-bytes`:
repositories that preparse-skip a generation keep the metadata-only fact
until a re-parse occurs (for example a new commit, a parser/config change,
or a forced full snapshot). An oversized fact without a downgradable whole-file
raw body cannot be downgraded this way; the handler
logs the fact kind and failure class (`failure_class="frame_too_large"`) and
emits a failure status frame, closing with a `terminal` frame when no facts
have been emitted yet (per the `collector-sdk/v1alpha4` contract, once facts
have been emitted the stream cannot emit `ResultTerminal` and the host
handles the failure).

## Prebuilt CI `.scip` Ingestion and Pure-Go `go/types`

1. **Prebuilt CI `.scip` artifacts (`internal/repo/git/scipprebuilt`)**: Automatically discovers `.scip` protobuf files at repo-local locations (`index.scip`, `*.scip`, `.eshu/*.scip`, `.scip/*.scip`, symlink-contained inside the repository root) and explicit `scip_artifact_paths` (`ESHU_SCIP_ARTIFACT_PATHS` CSV env fallback). Enforces `128 MiB` per-file and `16` per-repo caps, validates document paths and definition line bounds, emits `CALLS`/`REFERENCES` (`resolution_method="scip"`) and `IMPLEMENTS` (`implemented_interfaces_resolution_method="scip"`), stamps `exact_resolution_covered`/`exact_resolution_source`, and records `eshu_dp_collector_scip_artifacts_ingested_total`, `eshu_dp_collector_scip_artifacts_skipped_total`, and `eshu_dp_collector_scip_edges_emitted_total`.
2. **Pure-Go `go/types` pass (`internal/repo/git/gotypes`)**: Enabled by default (`go_types_enabled: false` or `ESHU_GO_TYPES_ENABLED=false` disables). Type-checks intra-repo Go packages without an external `go` binary, emits compiler-proven `CALLS`/`REFERENCES` (`resolution_method="compiler_type_check"`), structural `IMPLEMENTS`, Go framework roots (`gin`, `echo`, `fiber`), Go test roots (`Test*`, `Benchmark*`, `Fuzz*`, `Example*`, `TestMain`), and per-scope exactness blockers (`go_reflection_unresolved`, `go_unsafe_pointer`, `go_build_tag_excluded`, `go_cgo_unresolved`, `go_assembly_unresolved`, `go_unmodeled_framework`, `go_types_incomplete`). Validated `.scip` coverage clears `go_types_incomplete` per file while preserving dynamic blockers.

## Development

Requires Go `1.26.12` and CGO (`CGO_CFLAGS="-O2 -g -std=gnu17"` for tree-sitter C grammars):

```bash
make pre-push
make race
CGO_CFLAGS="-O2 -g -std=gnu17" go test ./... -run TestProducerFixtureConformance -count=1
```

## Documentation

Full collector integration, contract schemas, and deployment guides live in the [Eshu documentation](https://github.com/eshu-hq/eshu/tree/main/docs/public).

Collector-local references:

- [Telemetry reference](docs/reference/telemetry.md) — metric and span catalog, hybrid `Result.Telemetry` + OTLP export, W3C trace propagation, stderr log schema, and redaction guarantees.

## Contributing, security, and license

See [CONTRIBUTING.md](CONTRIBUTING.md) before opening a pull request. Report
security vulnerabilities privately as described in [SECURITY.md](SECURITY.md) —
do not open a public issue. Licensed under the MIT License; see
[LICENSE](LICENSE). Source files carry `SPDX-License-Identifier: MIT`.
