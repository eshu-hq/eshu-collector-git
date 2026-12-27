# gotypes

Pure-Go `go/types` exact-resolution and blocker emission.

The pass groups every discovered `.go` file (including `*_test.go` in
same-package and external test packages) by directory and package name,
resolves module paths from `go.mod`/`go.work`, evaluates `//go:build` /
`// +build` constraints plus implicit GOOS/GOARCH filename suffixes,
topologically type-checks intra-repo packages through an in-memory
source importer (falling back to the default/source standard-library
importers and finally to empty stubs), and never panics when the
runtime image has no GOROOT — unresolved imports become
`go_types_incomplete` instead.

Edges ride the existing `function_calls_scip` bucket with
`resolution_method: "compiler_type_check"` (`codeprovenance.MethodCompilerTypeCheck`,
`runtimecontract/v0.2.0`); a validated prebuilt
`.scip` artifact covering a file clears only that file's
`go_types_incomplete` blocker — every dynamic blocker
(`go_reflection_unresolved`, `go_unsafe_pointer`,
`go_build_tag_excluded`, `go_cgo_unresolved`,
`go_assembly_unresolved`, `go_unmodeled_framework`) stays.
Non-cleared blockers propagate repo-wide via
`scope_exactness_blockers`.
