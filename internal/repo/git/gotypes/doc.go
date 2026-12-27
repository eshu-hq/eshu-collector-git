// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package gotypes implements the pure-Go go/types exact-resolution pass. It
// type-checks intra-repository Go packages with go/parser, go/ast,
// go/token, go/types, go/build/constraint, and golang.org/x/mod/modfile —
// never an external go binary — and enriches parser payloads in place:
// compiler-proven CALLS/REFERENCES edges with resolution_method
// "compiler_type_check" (never "scip"), structural types.Implements results, Go framework and
// test dead-code roots, the closed seven-code exactness blocker taxonomy,
// and exact_resolution_covered stamps with source "go_types" for packages
// that check with zero incomplete-type errors.
package gotypes
