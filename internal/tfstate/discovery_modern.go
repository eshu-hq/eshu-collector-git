// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"fmt"
	"strings"
)

// validateGCSLocator mirrors eshu-collector-terraform-state v0.2.0.
func validateGCSLocator(locator string) error {
	if strings.HasSuffix(strings.ToLower(locator), ".tflock") {
		return fmt.Errorf("state locator must not target a .tflock lock file")
	}
	rest, ok := strings.CutPrefix(locator, "gs://")
	if !ok {
		return fmt.Errorf("gcs state locator must start with gs://")
	}
	bucket, object, ok := strings.Cut(rest, "/")
	if !ok || strings.TrimSpace(bucket) == "" || strings.TrimSpace(object) == "" {
		return fmt.Errorf("gcs state locator must include bucket and object")
	}
	if strings.HasSuffix(object, "/") {
		return fmt.Errorf("gcs state locator must name an exact object")
	}
	return nil
}

// validateAzureRMLocator mirrors eshu-collector-terraform-state v0.2.0.
func validateAzureRMLocator(locator string) error {
	if strings.HasSuffix(strings.ToLower(locator), ".tflock") {
		return fmt.Errorf("state locator must not target a .tflock lock file")
	}
	rest, ok := strings.CutPrefix(locator, "azurerm://")
	if !ok {
		return fmt.Errorf("azurerm state locator must start with azurerm://")
	}
	account, afterAccount, ok := strings.Cut(rest, "/")
	if !ok || !isValidAzureStorageAccount(account) {
		return fmt.Errorf("azurerm state locator must include a valid storage account name")
	}
	container, key, ok := strings.Cut(afterAccount, "/")
	if !ok || strings.TrimSpace(container) == "" || strings.TrimSpace(key) == "" {
		return fmt.Errorf("azurerm state locator must include storage account, container, and key")
	}
	if strings.HasSuffix(key, "/") {
		return fmt.Errorf("azurerm state locator must name an exact object")
	}
	return nil
}

// validateRemoteLocator mirrors eshu-collector-terraform-state v0.2.0.
func validateRemoteLocator(locator string) error {
	rest, ok := strings.CutPrefix(locator, "tfe://")
	if !ok {
		return fmt.Errorf("remote state locator must start with tfe://")
	}
	hostname, afterHost, ok := strings.Cut(rest, "/")
	if !ok || !isValidTFEHostname(hostname) {
		return fmt.Errorf("remote state locator must include a valid hostname")
	}
	org, workspace, ok := strings.Cut(afterHost, "/")
	if !ok || strings.TrimSpace(org) == "" || strings.TrimSpace(workspace) == "" ||
		strings.Contains(workspace, "/") {
		return fmt.Errorf("remote state locator must include organization and workspace")
	}
	return nil
}

// candidateFromModernSeed resolves one exact candidate from a gcs,
// azurerm, or remote (cloud alias) operator seed.
func candidateFromModernSeed(kind BackendKind, seed DiscoverySeed) (DiscoveryCandidate, error) {
	base := DiscoveryCandidate{
		Source:        DiscoveryCandidateSourceSeed,
		TargetScopeID: strings.TrimSpace(seed.TargetScopeID),
		RepoID:        strings.TrimSpace(seed.RepoID),
		PreviousETag:  seed.PreviousETag,
	}
	versionID := strings.TrimSpace(seed.VersionID)
	switch kind {
	case BackendGCS:
		bucket := strings.TrimSpace(seed.Bucket)
		if bucket == "" || strings.Contains(bucket, "/") {
			return DiscoveryCandidate{}, fmt.Errorf("gcs bucket must not be blank or contain /")
		}
		var object string
		if strings.TrimSpace(seed.Key) == "" {
			if strings.TrimSpace(seed.Prefix) == "" {
				return DiscoveryCandidate{}, fmt.Errorf("gcs key must not be blank")
			}
			object = gcsStateObject(seed.Prefix)
		} else {
			object = joinSeedObject(seed.Prefix, seed.Key)
		}
		if object == "" || strings.HasSuffix(object, "/") ||
			strings.HasSuffix(strings.ToLower(object), ".tflock") {
			return DiscoveryCandidate{}, fmt.Errorf("gcs key must name an exact object")
		}
		base.State = StateKey{BackendKind: BackendGCS, Locator: "gs://" + bucket + "/" + object, VersionID: versionID}
		if err := base.Validate(); err != nil {
			return DiscoveryCandidate{}, err
		}
		return base, nil
	case BackendAzureRM:
		if strings.TrimSpace(seed.Prefix) != "" {
			return DiscoveryCandidate{}, fmt.Errorf("azurerm prefix is unsupported; set key to the exact object")
		}
		account := strings.TrimSpace(seed.StorageAccountName)
		if !isValidAzureStorageAccount(account) {
			return DiscoveryCandidate{}, fmt.Errorf("azurerm storage_account_name must be 3-24 lowercase alphanumeric characters")
		}
		container := strings.TrimSpace(seed.ContainerName)
		if container == "" || strings.Contains(container, "/") {
			return DiscoveryCandidate{}, fmt.Errorf("azurerm container_name must not be blank or contain /")
		}
		object := strings.TrimLeft(strings.TrimSpace(seed.Key), "/")
		if object == "" || strings.HasSuffix(object, "/") ||
			strings.HasSuffix(strings.ToLower(object), ".tflock") {
			return DiscoveryCandidate{}, fmt.Errorf("azurerm key must name an exact object")
		}
		base.State = StateKey{
			BackendKind: BackendAzureRM,
			Locator:     "azurerm://" + account + "/" + container + "/" + object,
			VersionID:   versionID,
		}
		if err := base.Validate(); err != nil {
			return DiscoveryCandidate{}, err
		}
		return base, nil
	case BackendRemote:
		hostname := strings.ToLower(strings.TrimSpace(seed.Hostname))
		if hostname == "" {
			hostname = DefaultTFEHostname
		}
		if !isValidTFEHostname(hostname) {
			return DiscoveryCandidate{}, fmt.Errorf("remote hostname must be a valid hostname")
		}
		organization := strings.TrimSpace(seed.Organization)
		if organization == "" || strings.Contains(organization, "/") {
			return DiscoveryCandidate{}, fmt.Errorf("remote organization must not be blank")
		}
		workspace := strings.TrimSpace(seed.Workspace)
		if workspace == "" || strings.Contains(workspace, "/") {
			return DiscoveryCandidate{}, fmt.Errorf("remote workspace must not be blank")
		}
		base.State = StateKey{
			BackendKind: BackendRemote,
			Locator:     "tfe://" + hostname + "/" + organization + "/" + workspace,
			VersionID:   versionID,
		}
		base.Hostname = hostname
		if err := base.Validate(); err != nil {
			return DiscoveryCandidate{}, err
		}
		return base, nil
	default:
		return DiscoveryCandidate{}, fmt.Errorf("kind %q is unsupported", kind)
	}
}
