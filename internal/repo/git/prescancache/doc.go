// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package prescancache persists stat-, commit-, go.mod-, and parser-version-validated
// per-repository pre-scan caches (.eshu-prescan-cache) for eshu-collector-git so
// incremental delta snapshots reuse unchanged ImportsMap and Go semantic root
// results instead of re-scanning the full repository on every delta.
package prescancache
