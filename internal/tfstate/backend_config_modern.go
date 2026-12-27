// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"net"
	"strings"
)

// defaultGCSStateObject is the object name Terraform's GCS backend uses
// for the default workspace under the configured prefix.
const defaultGCSStateObject = "default.tfstate"

// defaultGCSPrefix is Terraform's documented GCS backend prefix default.
const defaultGCSPrefix = "terraform/state"

// gcsStateObject joins a GCS prefix and key into one exact object. A
// prefix alone names the default workspace object under it; a key that
// already ends in .tfstate is the exact object.
func gcsStateObject(prefix, key string) string {
	p := strings.Trim(strings.TrimSpace(prefix), "/")
	k := strings.TrimLeft(strings.TrimSpace(key), "/")
	switch {
	case k != "" && p != "":
		return p + "/" + k
	case k != "":
		return k
	case p != "":
		if strings.HasSuffix(p, ".tfstate") {
			return p
		}
		return p + "/" + defaultGCSStateObject
	default:
		return defaultGCSPrefix + "/" + defaultGCSStateObject
	}
}

// joinSeedObject joins a seed prefix and key the way
// eshu-collector-terraform-state does: either part may stand alone.
func joinSeedObject(prefix, key string) string {
	p := strings.Trim(strings.TrimSpace(prefix), "/")
	k := strings.TrimLeft(strings.TrimSpace(key), "/")
	switch {
	case p == "":
		return k
	case k == "":
		return p
	default:
		return p + "/" + k
	}
}

func isValidAzureStorageAccount(name string) bool {
	if len(name) < 3 || len(name) > 24 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

var metadataHosts = map[string]struct{}{
	"metadata.google.internal": {},
	"metadata":                 {},
	"instance-data":            {},
}

func isValidTFEHostname(hostname string) bool {
	trimmed := strings.TrimSpace(hostname)
	if trimmed == "" || trimmed != hostname {
		return false
	}
	if strings.ContainsAny(trimmed, "@/?#\\ ") || strings.Contains(trimmed, "://") {
		return false
	}
	host := trimmed
	if h, _, err := net.SplitHostPort(trimmed); err == nil {
		host = h
	}
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "" {
		return false
	}
	if _, denied := metadataHosts[lower]; denied {
		return false
	}
	if ip := net.ParseIP(lower); ip != nil && ip.IsLinkLocalUnicast() {
		return false
	}
	return true
}

// backendConfigGCSCandidate derives a GCS candidate. Bucket must resolve
// exactly; prefix, when present, must also resolve. The exact object is
// the default workspace object under the prefix (see gcsStateObject).
func backendConfigGCSCandidate(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
	repoLocalPath string,
) (DiscoveryCandidate, bool) {
	bucket, bucketOK := resolveBackendConfigAttribute(backend, "bucket", resolution)
	if !bucketOK {
		return DiscoveryCandidate{}, false
	}
	prefix := ""
	if strings.TrimSpace(backendStringValue(backend, "prefix")) != "" {
		resolved, ok := resolveBackendConfigAttribute(backend, "prefix", resolution)
		if !ok {
			return DiscoveryCandidate{}, false
		}
		prefix = resolved
	}
	object := gcsStateObject(prefix, "")
	if strings.HasSuffix(object, "/") || strings.HasSuffix(strings.ToLower(object), ".tflock") {
		return DiscoveryCandidate{}, false
	}
	return DiscoveryCandidate{
		State: StateKey{
			BackendKind: BackendGCS,
			Locator:     "gs://" + bucket + "/" + object,
		},
		Source:     DiscoveryCandidateSourceGraph,
		RepoID:     strings.TrimSpace(repoID),
		BackendUID: terraformBackendUID(repoID, repoLocalPath, backend),
	}, true
}

// backendConfigAzureRMCandidate derives an AzureRM candidate from exact
// storage_account_name, container_name, and key values.
func backendConfigAzureRMCandidate(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
	repoLocalPath string,
) (DiscoveryCandidate, bool) {
	account, accountOK := resolveBackendConfigAttribute(backend, "storage_account_name", resolution)
	container, containerOK := resolveBackendConfigAttribute(backend, "container_name", resolution)
	key, keyOK := resolveBackendConfigAttribute(backend, "key", resolution)
	if !accountOK || !containerOK || !keyOK {
		return DiscoveryCandidate{}, false
	}
	if !isValidAzureStorageAccount(account) || strings.HasSuffix(key, "/") ||
		strings.HasSuffix(strings.ToLower(key), ".tflock") {
		return DiscoveryCandidate{}, false
	}
	return DiscoveryCandidate{
		State: StateKey{
			BackendKind: BackendAzureRM,
			Locator:     "azurerm://" + account + "/" + container + "/" + key,
		},
		Source:     DiscoveryCandidateSourceGraph,
		RepoID:     strings.TrimSpace(repoID),
		BackendUID: terraformBackendUID(repoID, repoLocalPath, backend),
	}, true
}

// backendConfigRemoteCandidate derives a remote (or cloud) candidate.
// Organization and a named workspace must resolve exactly; a workspace
// prefix names many workspaces, so it never yields an exact candidate.
// Hostname defaults to DefaultTFEHostname when omitted.
func backendConfigRemoteCandidate(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
	repoLocalPath string,
) (DiscoveryCandidate, bool) {
	if strings.TrimSpace(backendStringValue(backend, "workspace_prefix")) != "" {
		return DiscoveryCandidate{}, false
	}
	organization, orgOK := resolveBackendConfigAttribute(backend, "organization", resolution)
	workspace, wsOK := resolveBackendConfigAttribute(backend, "workspace", resolution)
	if !orgOK || !wsOK {
		return DiscoveryCandidate{}, false
	}
	if strings.Contains(organization, "/") || strings.Contains(workspace, "/") {
		return DiscoveryCandidate{}, false
	}
	hostname := DefaultTFEHostname
	if strings.TrimSpace(backendStringValue(backend, "hostname")) != "" {
		resolved, ok := resolveBackendConfigAttribute(backend, "hostname", resolution)
		if !ok {
			return DiscoveryCandidate{}, false
		}
		hostname = strings.ToLower(resolved)
	}
	if !isValidTFEHostname(hostname) {
		return DiscoveryCandidate{}, false
	}
	return DiscoveryCandidate{
		State: StateKey{
			BackendKind: BackendRemote,
			Locator:     "tfe://" + hostname + "/" + organization + "/" + workspace,
		},
		Source:     DiscoveryCandidateSourceGraph,
		RepoID:     strings.TrimSpace(repoID),
		Hostname:   hostname,
		BackendUID: terraformBackendUID(repoID, repoLocalPath, backend),
	}, true
}

func backendConfigGCSExpressionWarnings(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
) []BackendExpressionWarning {
	return backendExpressionWarningsForAttributes(repoID, backend, resolution, []string{"bucket", "prefix"})
}

func backendConfigAzureRMExpressionWarnings(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
) []BackendExpressionWarning {
	return backendExpressionWarningsForAttributes(repoID, backend, resolution,
		[]string{"storage_account_name", "container_name", "key"})
}

func backendConfigRemoteExpressionWarnings(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
) []BackendExpressionWarning {
	warnings := backendExpressionWarningsForAttributes(repoID, backend, resolution,
		[]string{"hostname", "organization", "workspace"})
	if strings.TrimSpace(backendStringValue(backend, "workspace_prefix")) != "" {
		warnings = append(warnings, backendExpressionWarningForAttribute(
			repoID, backend, "workspace_prefix",
			backendAttributeDecision{
				ok:             false,
				reason:         backendWarningReasonWorkspaceKeyPrefix,
				expressionKind: backendExpressionKind(backendStringValue(backend, "workspace_prefix")),
			},
		))
	}
	return warnings
}

// backendExpressionWarningsForAttributes warns for each named attribute
// that is present but did not resolve to an exact literal.
func backendExpressionWarningsForAttributes(
	repoID string,
	backend map[string]any,
	resolution backendResolutionContext,
	attributes []string,
) []BackendExpressionWarning {
	var warnings []BackendExpressionWarning
	for _, attributeName := range attributes {
		if strings.TrimSpace(backendStringValue(backend, attributeName)) == "" {
			continue
		}
		decision := resolveBackendConfigAttributeDecision(backend, attributeName, resolution)
		if decision.ok {
			continue
		}
		warnings = append(warnings, backendExpressionWarningForAttribute(repoID, backend, attributeName, decision))
	}
	return warnings
}
