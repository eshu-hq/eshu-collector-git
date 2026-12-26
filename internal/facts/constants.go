// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package facts

// Fact-kind and schema-version constants for satellite-emitted fact families.
const (
	// CodeownersOwnershipFactKind identifies one CODEOWNERS pattern-to-owners mapping.
	CodeownersOwnershipFactKind = "codeowners.ownership"
	// CodeownersSchemaVersionV1 is the first codeowners fact schema.
	CodeownersSchemaVersionV1 = "1.0.0"

	// SubmodulePinFactKind identifies one declared or observed git submodule pin.
	SubmodulePinFactKind = "submodule.pin"
	// SubmoduleSchemaVersionV1 is the first submodule fact schema.
	SubmoduleSchemaVersionV1 = "1.0.0"

	// RuntimeDeclarationVersionFactKind identifies one declared runtime version pin.
	RuntimeDeclarationVersionFactKind = "runtime_declaration.version"
	// RuntimeDeclarationSchemaVersionV1 is the first runtime declaration fact schema.
	RuntimeDeclarationSchemaVersionV1 = "1.0.0"

	// CICDWorkflowImageEvidenceFactKind identifies static workflow image/deploy evidence.
	CICDWorkflowImageEvidenceFactKind = "ci.workflow_image_evidence"
	// CICDSchemaVersion is the CI/CD evidence fact schema version.
	CICDSchemaVersion = "1.0.0"

	// ServiceCatalogEntityFactKind identifies one provider-native catalog entity.
	ServiceCatalogEntityFactKind = "service_catalog.entity"
	// ServiceCatalogOwnershipFactKind identifies one catalog ownership claim.
	ServiceCatalogOwnershipFactKind = "service_catalog.ownership"
	// ServiceCatalogRepositoryLinkFactKind identifies one declared source link.
	ServiceCatalogRepositoryLinkFactKind = "service_catalog.repository_link"
	// ServiceCatalogDependencyFactKind identifies one declared catalog dependency.
	ServiceCatalogDependencyFactKind = "service_catalog.dependency"
	// ServiceCatalogAPILinkFactKind identifies one provided or consumed API link.
	ServiceCatalogAPILinkFactKind = "service_catalog.api_link"
	// ServiceCatalogOperationalLinkFactKind identifies one operational link.
	ServiceCatalogOperationalLinkFactKind = "service_catalog.operational_link"
	// ServiceCatalogScorecardDefinitionFactKind identifies one scorecard rule definition.
	ServiceCatalogScorecardDefinitionFactKind = "service_catalog.scorecard_definition"
	// ServiceCatalogScorecardResultFactKind identifies one entity scorecard result.
	ServiceCatalogScorecardResultFactKind = "service_catalog.scorecard_result"
	// ServiceCatalogWarningFactKind identifies non-fatal service-catalog warnings.
	ServiceCatalogWarningFactKind = "service_catalog.warning"
	// ServiceCatalogSchemaVersionV1 is the first service catalog schema.
	ServiceCatalogSchemaVersionV1 = "1.0.0"

	// ObservabilitySourceInstanceFactKind identifies one configured observability source.
	ObservabilitySourceInstanceFactKind = "observability.source_instance"
	// ObservabilityDeclaredFolderFactKind identifies declared Grafana folder metadata.
	ObservabilityDeclaredFolderFactKind = "observability.declared_folder"
	// ObservabilityDeclaredDashboardFactKind identifies declared Grafana dashboard metadata.
	ObservabilityDeclaredDashboardFactKind = "observability.declared_dashboard"
	// ObservabilityDeclaredDatasourceFactKind identifies declared Grafana datasource metadata.
	ObservabilityDeclaredDatasourceFactKind = "observability.declared_datasource"
	// ObservabilityDeclaredAlertRuleFactKind identifies declared Grafana alert rule metadata.
	ObservabilityDeclaredAlertRuleFactKind = "observability.declared_alert_rule"
	// ObservabilityDeclaredScrapeConfigFactKind identifies declared Prometheus/Mimir scrape metadata.
	ObservabilityDeclaredScrapeConfigFactKind = "observability.declared_scrape_config"
	// ObservabilityDeclaredMetricRuleFactKind identifies declared Prometheus/Mimir rule metadata.
	ObservabilityDeclaredMetricRuleFactKind = "observability.declared_metric_rule"
	// ObservabilityDeclaredMetricRouteFactKind identifies declared metric pipeline route metadata.
	ObservabilityDeclaredMetricRouteFactKind = "observability.declared_metric_route"
	// ObservabilityDeclaredLogRouteFactKind identifies declared log pipeline route metadata.
	ObservabilityDeclaredLogRouteFactKind = "observability.declared_log_route"
	// ObservabilityDeclaredTraceRouteFactKind identifies declared trace pipeline route metadata.
	ObservabilityDeclaredTraceRouteFactKind = "observability.declared_trace_route"
	// ObservabilityAppliedResourceFactKind identifies applied observability resource metadata.
	ObservabilityAppliedResourceFactKind = "observability.applied_resource"
	// ObservabilityAppliedSyncStateFactKind identifies applied sync/health state metadata.
	ObservabilityAppliedSyncStateFactKind = "observability.applied_sync_state"
	// ObservabilityCoverageWarningFactKind identifies source-local coverage warnings.
	ObservabilityCoverageWarningFactKind = "observability.coverage_warning"
	// ObservabilitySchemaVersionV1 is the first observability evidence schema.
	ObservabilitySchemaVersionV1 = "1.0.0"
)
