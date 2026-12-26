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

## Development

Requires Go `1.26.12` and CGO (`CGO_CFLAGS="-O2 -g -std=gnu17"` for tree-sitter C grammars):

```bash
make pre-push
make race
```

## Documentation

Full collector integration, contract schemas, and deployment guides live in the [Eshu documentation](https://github.com/eshu-hq/eshu/tree/main/docs/public).
