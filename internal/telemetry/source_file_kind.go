// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package telemetry

const (
	SourceFileKindCode            = "code"
	SourceFileKindPackageManifest = "package_manifest"
	SourceFileKindConfig          = "config"
	SourceFileKindOther           = "other"

	EntityTypeVariable   = "Variable"
	ConfigKindDependency = "dependency"
)

// ContentEntitySourceFileKind classifies a content entity into a bounded
// source_file_kind label (code, package_manifest, config, other).
func ContentEntitySourceFileKind(entityType, artifactType, configKind string) string {
	if entityType == EntityTypeVariable && configKind == ConfigKindDependency {
		return SourceFileKindPackageManifest
	}
	if artifactType == "" {
		return SourceFileKindCode
	}
	if isConfigArtifactType(artifactType) {
		return SourceFileKindConfig
	}
	return SourceFileKindOther
}

func isConfigArtifactType(artifactType string) bool {
	switch artifactType {
	case "dockerfile", "docker_compose", "github_actions_workflow",
		"terraform_hcl", "terraform_template_text",
		"helm_helper_tpl", "go_template_yaml", "jinja_yaml",
		"yaml_template", "jinja_text_template", "text_template",
		"nginx_config", "nginx_config_template",
		"apache_config", "apache_config_template",
		"generic_config", "generic_config_template",
		"ansible_inventory", "ansible_vars", "ansible_playbook",
		"ansible_role", "ansible_task_entrypoint":
		return true
	default:
		return false
	}
}
