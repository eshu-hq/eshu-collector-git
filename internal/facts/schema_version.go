// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package facts

import (
	"maps"

	"github.com/eshu-hq/eshu-collector-git/internal/facts/cloud"
	"github.com/eshu-hq/eshu-collector-git/internal/facts/code"
	"github.com/eshu-hq/eshu-collector-git/internal/facts/docs"
)

// SupportedSchemaVersions returns a copy of the schema versions emitted by the
// Git repository collector so freshness hints and content versions remain
// deterministic and sensitive to any schema bump.
func SupportedSchemaVersions() map[string]string {
	out := map[string]string{
		"repository":                              "1.0.0",
		"file":                                    "1.0.0",
		"content":                                 "1.0.0",
		"content_entity":                          "1.0.0",
		"shared_followup":                         "1.0.0",
		code.DataflowScannedFactKind:              "1.0.0",
		code.DataflowFunctionFactKind:             "1.0.0",
		code.TaintEvidenceFactKind:                "1.0.0",
		code.InterprocEvidenceFactKind:            "1.0.0",
		code.FunctionSummaryFactKind:              "1.0.0",
		code.FunctionSourceFactKind:               "1.0.0",
		CodeownersOwnershipFactKind:               CodeownersSchemaVersionV1,
		SubmodulePinFactKind:                      SubmoduleSchemaVersionV1,
		RuntimeDeclarationVersionFactKind:         RuntimeDeclarationSchemaVersionV1,
		CICDWorkflowImageEvidenceFactKind:         CICDSchemaVersion,
		cloud.TerraformStateCandidateFactKind:     cloud.TerraformStateCandidateSchemaVersion,
		cloud.TerraformStateWarningFactKind:       cloud.TerraformStateWarningSchemaVersion,
		ServiceCatalogEntityFactKind:              ServiceCatalogSchemaVersionV1,
		ServiceCatalogOwnershipFactKind:           ServiceCatalogSchemaVersionV1,
		ServiceCatalogRepositoryLinkFactKind:      ServiceCatalogSchemaVersionV1,
		ServiceCatalogDependencyFactKind:          ServiceCatalogSchemaVersionV1,
		ServiceCatalogAPILinkFactKind:             ServiceCatalogSchemaVersionV1,
		ServiceCatalogOperationalLinkFactKind:     ServiceCatalogSchemaVersionV1,
		ServiceCatalogScorecardDefinitionFactKind: ServiceCatalogSchemaVersionV1,
		ServiceCatalogScorecardResultFactKind:     ServiceCatalogSchemaVersionV1,
		ServiceCatalogWarningFactKind:             ServiceCatalogSchemaVersionV1,
		ObservabilitySourceInstanceFactKind:       ObservabilitySchemaVersionV1,
		ObservabilityDeclaredFolderFactKind:       ObservabilitySchemaVersionV1,
		ObservabilityDeclaredDashboardFactKind:    ObservabilitySchemaVersionV1,
		ObservabilityDeclaredDatasourceFactKind:   ObservabilitySchemaVersionV1,
		ObservabilityDeclaredAlertRuleFactKind:    ObservabilitySchemaVersionV1,
		ObservabilityDeclaredScrapeConfigFactKind: ObservabilitySchemaVersionV1,
		ObservabilityDeclaredMetricRuleFactKind:   ObservabilitySchemaVersionV1,
		ObservabilityDeclaredMetricRouteFactKind:  ObservabilitySchemaVersionV1,
		ObservabilityDeclaredLogRouteFactKind:     ObservabilitySchemaVersionV1,
		ObservabilityDeclaredTraceRouteFactKind:   ObservabilitySchemaVersionV1,
		ObservabilityAppliedResourceFactKind:      ObservabilitySchemaVersionV1,
		ObservabilityAppliedSyncStateFactKind:     ObservabilitySchemaVersionV1,
		ObservabilityCoverageWarningFactKind:      ObservabilitySchemaVersionV1,
	}
	for _, kind := range docs.FactKinds() {
		if version, ok := docs.SchemaVersion(kind); ok {
			out[kind] = version
		}
	}
	return maps.Clone(out)
}

// ServiceCatalogSchemaVersion returns the schema version for a service-catalog fact kind.
func ServiceCatalogSchemaVersion(factKind string) (string, bool) {
	switch factKind {
	case ServiceCatalogEntityFactKind,
		ServiceCatalogOwnershipFactKind,
		ServiceCatalogRepositoryLinkFactKind,
		ServiceCatalogDependencyFactKind,
		ServiceCatalogAPILinkFactKind,
		ServiceCatalogOperationalLinkFactKind,
		ServiceCatalogScorecardDefinitionFactKind,
		ServiceCatalogScorecardResultFactKind,
		ServiceCatalogWarningFactKind:
		return ServiceCatalogSchemaVersionV1, true
	default:
		return "", false
	}
}
