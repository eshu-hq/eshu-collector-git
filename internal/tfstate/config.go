// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"encoding/json"
	"fmt"
	"strings"
)

type collectorConfiguration struct {
	Discovery discoveryConfiguration `json:"discovery"`
}

type discoveryConfiguration struct {
	Graph                bool                             `json:"graph"`
	Seeds                []seedConfig                     `json:"seeds"`
	LocalRepos           []string                         `json:"local_repos"`
	BackendFilters       []backendFilterConfig            `json:"backend_filters"`
	LocalStateCandidates localStateCandidatesPolicyConfig `json:"local_state_candidates"`
}

type backendFilterConfig struct {
	TargetScopeID      string `json:"target_scope_id"`
	BackendKind        string `json:"backend_kind"`
	Bucket             string `json:"bucket"`
	Key                string `json:"key"`
	Prefix             string `json:"prefix"`
	Region             string `json:"region"`
	StorageAccountName string `json:"storage_account_name"`
	StorageAccount     string `json:"storage_account"`
	ContainerName      string `json:"container_name"`
	Container          string `json:"container"`
	Hostname           string `json:"hostname"`
	Organization       string `json:"organization"`
	Workspace          string `json:"workspace"`
}

type localStateCandidatesPolicyConfig struct {
	Mode     string                      `json:"mode"`
	Approved []localStateCandidateConfig `json:"approved"`
	Ignored  []localStateCandidateConfig `json:"ignored"`
}

type localStateCandidateConfig struct {
	RepoID        string `json:"repo_id"`
	Path          string `json:"path"`
	TargetScopeID string `json:"target_scope_id"`
}

type seedConfig struct {
	Kind                    string `json:"kind"`
	TargetScopeID           string `json:"target_scope_id"`
	Path                    string `json:"path"`
	RepoID                  string `json:"repo_id"`
	Bucket                  string `json:"bucket"`
	Key                     string `json:"key"`
	Prefix                  string `json:"prefix"`
	Region                  string `json:"region"`
	StorageAccountName      string `json:"storage_account_name"`
	StorageAccount          string `json:"storage_account"`
	ContainerName           string `json:"container_name"`
	Container               string `json:"container"`
	Hostname                string `json:"hostname"`
	Organization            string `json:"organization"`
	Workspace               string `json:"workspace"`
	VersionID               string `json:"version_id"`
	DynamoDBTable           string `json:"dynamodb_table"`
	LegacyDynamoDBLockTable string `json:"dynamodb_lock_table"`
}

func firstNonBlank(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ParseDiscoveryConfig parses the Terraform-state collector-instance JSON used
// by workflow configuration into the resolver's typed discovery config.
func ParseDiscoveryConfig(raw string) (DiscoveryConfig, error) {
	var parsed collectorConfiguration
	if err := json.Unmarshal([]byte(normalizeJSON(raw)), &parsed); err != nil {
		return DiscoveryConfig{}, fmt.Errorf("terraform state discovery configuration: %w", err)
	}
	config := DiscoveryConfig{
		Graph:          parsed.Discovery.Graph,
		LocalRepos:     normalizedRepoIDs(parsed.Discovery.LocalRepos),
		BackendFilters: backendFilters(parsed.Discovery.BackendFilters),
		Seeds:          make([]DiscoverySeed, 0, len(parsed.Discovery.Seeds)),
		LocalStateCandidates: LocalStateCandidatePolicy{
			Mode:     localStateCandidateMode(parsed.Discovery.LocalStateCandidates.Mode),
			Approved: localStateCandidateRefs(parsed.Discovery.LocalStateCandidates.Approved),
			Ignored:  localStateCandidateRefs(parsed.Discovery.LocalStateCandidates.Ignored),
		},
	}
	for _, seed := range parsed.Discovery.Seeds {
		config.Seeds = append(config.Seeds, DiscoverySeed{
			Kind:               normalizeBackendKind(seed.Kind),
			TargetScopeID:      strings.TrimSpace(seed.TargetScopeID),
			Path:               strings.TrimSpace(seed.Path),
			RepoID:             strings.TrimSpace(seed.RepoID),
			Bucket:             strings.TrimSpace(seed.Bucket),
			Key:                strings.TrimLeft(strings.TrimSpace(seed.Key), "/"),
			Prefix:             strings.TrimLeft(strings.TrimSpace(seed.Prefix), "/"),
			Region:             strings.ToLower(strings.TrimSpace(seed.Region)),
			StorageAccountName: firstNonBlank(seed.StorageAccountName, seed.StorageAccount),
			ContainerName:      firstNonBlank(seed.ContainerName, seed.Container),
			Hostname:           strings.ToLower(strings.TrimSpace(seed.Hostname)),
			Organization:       strings.TrimSpace(seed.Organization),
			Workspace:          strings.TrimSpace(seed.Workspace),
			VersionID:          strings.TrimSpace(seed.VersionID),
			DynamoDBTable:      seedDynamoDBTable(seed),
		})
	}
	return config, nil
}

func backendFilters(configs []backendFilterConfig) []DiscoveryBackendFilter {
	filters := make([]DiscoveryBackendFilter, 0, len(configs))
	for _, config := range configs {
		filters = append(filters, DiscoveryBackendFilter{
			TargetScopeID:      strings.TrimSpace(config.TargetScopeID),
			BackendKind:        normalizeBackendKind(config.BackendKind),
			Bucket:             strings.TrimSpace(config.Bucket),
			Key:                strings.Trim(strings.TrimSpace(config.Key), "/"),
			Prefix:             strings.TrimLeft(strings.TrimSpace(config.Prefix), "/"),
			Region:             strings.ToLower(strings.TrimSpace(config.Region)),
			StorageAccountName: firstNonBlank(config.StorageAccountName, config.StorageAccount),
			ContainerName:      firstNonBlank(config.ContainerName, config.Container),
			Hostname:           strings.ToLower(strings.TrimSpace(config.Hostname)),
			Organization:       strings.TrimSpace(config.Organization),
			Workspace:          strings.TrimSpace(config.Workspace),
		})
	}
	return normalizedBackendFilters(filters)
}

func localStateCandidateMode(value string) LocalStateCandidateMode {
	mode := LocalStateCandidateMode(strings.ToLower(strings.TrimSpace(value)))
	if mode == "" {
		return LocalStateCandidateModeDiscoverOnly
	}
	return mode
}

func localStateCandidateRefs(configs []localStateCandidateConfig) []LocalStateCandidateRef {
	refs := make([]LocalStateCandidateRef, 0, len(configs))
	for _, config := range configs {
		ref := (LocalStateCandidateRef{
			RepoID:        config.RepoID,
			RelativePath:  config.Path,
			TargetScopeID: config.TargetScopeID,
		}).normalized()
		if ref.RepoID == "" || ref.RelativePath == "" {
			continue
		}
		refs = append(refs, ref)
	}
	return refs
}

func seedDynamoDBTable(seed seedConfig) string {
	if table := strings.TrimSpace(seed.DynamoDBTable); table != "" {
		return table
	}
	return strings.TrimSpace(seed.LegacyDynamoDBLockTable)
}

func normalizeJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "{}"
	}
	return trimmed
}
