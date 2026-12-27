# scipprebuilt

Prebuilt CI `.scip` artifact discovery and pure-Go protobuf ingestion.

Discovery (`Discover`) checks configured `scip_artifact_paths` plus the
repo-local well-known locations (`index.scip`, `*.scip`, `.eshu/*.scip`,
`.scip/*.scip`) outside the normal ignore machinery so untracked
CI-dropped artifacts are found. Repo-local symlinks must resolve inside
the canonical repository root. At most 16 artifacts are accepted per
repository and each artifact is capped at 128 MiB.

Ingestion (`Ingest`) validates every document path against the parsed
files and every bound definition line against the file's line bounds.
An artifact with zero valid bound definitions is skipped with reason
`no_matching_files` and stamps nothing. Accepted artifacts emit `CALLS`
and `REFERENCES` edges with `resolution_method: "scip"` — never any
other method — and stamp covered files `exact_resolution_source:
"scip"` (merging to `"scip+go_types"` when the go/types pass also
covers the file).
