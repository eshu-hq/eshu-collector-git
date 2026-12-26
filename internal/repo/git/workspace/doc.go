// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package workspace implements satellite-owned Git workspace operations:
// authenticated clone/fetch/checkout (with credentials accepted only via call
// parameters, never argv/env or logs), managed filesystem copy with blob-bound
// commit verification, and cumulative Git delta computation with fallback
// classification.
package workspace
