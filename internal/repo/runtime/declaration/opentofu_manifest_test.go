// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package declaration

import "testing"

// TestIsIACManifestPathAdmitsOpenTofuSpellings proves the IaC manifest
// classifier admits every Terraform/OpenTofu spelling parser v0.2.0
// dispatches to HCL, not only .tf.
func TestIsIACManifestPathAdmitsOpenTofuSpellings(t *testing.T) {
	t.Parallel()

	for _, admitted := range []string{
		"main.tf",
		"infra/main.tf",
		"main.tofu",
		"infra/main.tofu",
		"main.tf.json",
		"infra/backend.tf.json",
		"main.tofu.json",
		"infra/remote.tofu.json",
		"MAIN.TF.JSON",
		"infra/MAIN.TOFU",
	} {
		if !IsIACManifestPath(admitted) {
			t.Errorf("IsIACManifestPath(%q) = false, want true", admitted)
		}
	}
	for _, rejected := range []string{
		"infra/main.tf.bak",
		"infra/main.tofu.bak",
		"infra/main.tf.json.bak",
		"node_modules/infra/main.tofu",
		"vendor/infra/backend.tf.json",
		"docs/notes.txt",
	} {
		if IsIACManifestPath(rejected) {
			t.Errorf("IsIACManifestPath(%q) = true, want false", rejected)
		}
	}
}
