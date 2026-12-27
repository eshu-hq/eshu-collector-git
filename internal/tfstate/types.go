// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate

import (
	"fmt"
	"strings"
)

// BackendKind identifies the Terraform state backend family.
type BackendKind string

const (
	// BackendLocal identifies an exact operator-approved local state file.
	BackendLocal BackendKind = "local"
	// BackendS3 identifies an exact S3 object state backend.
	BackendS3 BackendKind = "s3"
	// BackendGCS identifies a Google Cloud Storage state backend.
	BackendGCS BackendKind = "gcs"
	// BackendAzureRM identifies an Azure Blob Storage state backend.
	BackendAzureRM BackendKind = "azurerm"
	// BackendRemote identifies an HCP Terraform / Terraform Enterprise
	// state backend. Terraform's top-level "cloud" block is an alias for
	// this kind (see normalizeBackendKind), matching
	// eshu-collector-terraform-state.
	BackendRemote BackendKind = "remote"
	// BackendTerragrunt identifies a Terragrunt source that resolves to
	// another backend.
	BackendTerragrunt BackendKind = "terragrunt"

	// DefaultTFEHostname is the default HCP Terraform API host when a
	// remote/cloud backend omits hostname.
	DefaultTFEHostname = "app.terraform.io"
)

// normalizeBackendKind lowercases a configured backend kind and maps the
// Terraform "cloud" block alias to canonical BackendRemote ("remote").
func normalizeBackendKind(raw string) BackendKind {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "cloud" {
		return BackendRemote
	}
	return BackendKind(trimmed)
}

// StateKey identifies one exact state snapshot source.
type StateKey struct {
	BackendKind BackendKind
	Locator     string
	VersionID   string
}

// Validate checks the durable identity for a Terraform state source.
func (k StateKey) Validate() error {
	switch k.BackendKind {
	case BackendLocal, BackendS3, BackendGCS, BackendAzureRM, BackendRemote, BackendTerragrunt:
	default:
		return fmt.Errorf("unsupported terraform state backend kind %q", k.BackendKind)
	}
	if strings.TrimSpace(k.Locator) == "" {
		return fmt.Errorf("terraform state source locator must not be blank")
	}
	return nil
}
