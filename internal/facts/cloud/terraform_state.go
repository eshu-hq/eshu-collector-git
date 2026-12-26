// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cloud

const (
	// TerraformStateCandidateFactKind identifies one repo-local Terraform state
	// file candidate observed by the Git collector without raw state content.
	TerraformStateCandidateFactKind = "terraform_state_candidate"
	// TerraformStateWarningFactKind identifies a non-fatal Terraform state warning.
	TerraformStateWarningFactKind = "terraform_state_warning"

	// TerraformStateCandidateSchemaVersion is the first candidate fact schema.
	TerraformStateCandidateSchemaVersion = "1.0.0"
	// TerraformStateWarningSchemaVersion is the first warning fact schema.
	TerraformStateWarningSchemaVersion = "1.0.0"
)
