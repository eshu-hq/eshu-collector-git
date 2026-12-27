// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import "strings"

func normalizedBackendFilters(filters []DiscoveryBackendFilter) []DiscoveryBackendFilter {
	normalized := make([]DiscoveryBackendFilter, 0, len(filters))
	seen := map[DiscoveryBackendFilter]struct{}{}
	for _, filter := range filters {
		item := DiscoveryBackendFilter{
			TargetScopeID:      strings.TrimSpace(filter.TargetScopeID),
			BackendKind:        normalizeBackendKind(string(filter.BackendKind)),
			Bucket:             strings.TrimSpace(filter.Bucket),
			Key:                strings.Trim(strings.TrimSpace(filter.Key), "/"),
			Prefix:             strings.TrimLeft(strings.TrimSpace(filter.Prefix), "/"),
			Region:             strings.ToLower(strings.TrimSpace(filter.Region)),
			StorageAccountName: strings.TrimSpace(filter.StorageAccountName),
			ContainerName:      strings.TrimSpace(filter.ContainerName),
			Hostname:           strings.ToLower(strings.TrimSpace(filter.Hostname)),
			Organization:       strings.TrimSpace(filter.Organization),
			Workspace:          strings.TrimSpace(filter.Workspace),
		}
		if item == (DiscoveryBackendFilter{}) {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		normalized = append(normalized, item)
	}
	return normalized
}
