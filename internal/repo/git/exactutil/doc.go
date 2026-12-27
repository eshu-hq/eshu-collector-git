// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package exactutil provides shared parsed-file entity and edge helpers for
// the exact-resolution passes (prebuilt SCIP ingestion and the pure-Go
// go/types pass). It operates only on the open parsed-file payload maps the
// parser already produces: entity buckets ([]map[string]any) plus the
// function_calls_scip edge bucket. It never introduces new fact kinds.
package exactutil
