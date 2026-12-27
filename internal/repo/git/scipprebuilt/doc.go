// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package scipprebuilt discovers and ingests prebuilt CI .scip artifacts in
// pure Go (protobuf decoding only; no external scip-* binaries). Validated
// artifacts enrich the parser's parsed-file payloads in place: definitions
// stamp scip_symbol, occurrences become function_calls_scip edges with
// resolution_method "scip", SymbolInformation implementation relationships
// become implemented_interfaces, and covered files are stamped
// exact_resolution_covered with source "scip".
package scipprebuilt
