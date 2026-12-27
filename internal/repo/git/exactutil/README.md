# exactutil

Shared helpers for the exact-resolution passes in `scipprebuilt` and
`gotypes`. Everything here mutates parser payload maps in place: entity
bucket items gain analysis metadata (`exact_resolution_covered`,
`exact_resolution_source`, `exactness_blockers`,
`scope_exactness_blockers`, `implemented_interfaces`,
`implemented_interfaces_resolution_method`, `dead_code_root_kinds`,
`framework`, `scip_symbol`) and `function_calls_scip` gains deduplicated
exact edges. List metadata is always stored as sorted, deduplicated
`[]string` and read tolerantly from `[]string`, `[]any`, or a bare string.
