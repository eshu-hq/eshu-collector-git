# eshu-collector-git

Standalone Git repository satellite collector for [Eshu](https://github.com/eshu-hq/eshu). It clones, copies, or snapshots a Git repository, parses admitted files with [`eshu-parser`](https://github.com/eshu-hq/eshu-parser), applies content-store redaction policies, and streams [`collector-sdk/v1alpha4`](https://github.com/eshu-hq/eshu-sdk) NDJSON fact frames to stdout. It never connects to Postgres or Neo4j.

## Architecture

```mermaid
flowchart LR
  Host["Eshu Host\n(collector-sdk/v1alpha4)"] -- "stdin: Request JSON\n(repo + optional cred)" --> Sat["eshu-collector-git-satellite"]
  Sat --> WS["workspace\n(clone / fetch / managed copy / delta)"]
  WS --> Disc["discovery + eshu-parser v0.1.0\n+ SCIP + content-store redaction"]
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
| `seed --dest DIR [--image-ref REF]` | Install the collector binary and stamped `manifest.yaml` for init-container seeding. |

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
| `parse_workers`, `emit_dataflow`, `scip_enabled`, `scip_languages`, `ignored_path_globs`, `preserved_path_globs` | Discovery, parser concurrency, SCIP, and dataflow options. |

## Development

Requires Go `1.26.12` and CGO (`CGO_CFLAGS="-O2 -g -std=gnu17"` for tree-sitter C grammars):

```bash
make pre-push
make race
```

## Documentation

Full collector integration, contract schemas, and deployment guides live in the [Eshu documentation](https://github.com/eshu-hq/eshu/tree/main/docs/public).
