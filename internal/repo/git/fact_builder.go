// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	gitcontent "github.com/eshu-hq/eshu-collector-git/internal/git/content"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/codeowners"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/docs"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/model"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/observability"
	runtimedeclaration "github.com/eshu-hq/eshu-collector-git/internal/repo/git/runtime/declaration"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/service/catalog"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/submodule"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/tfstate"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workflow/image"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-parser/shared"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/scope"
)

const factStreamBuffer = 500

// StreamFacts streams every fact envelope for snapshot through emit in
// production emission order, returning exact post-drain counts and freshness
// metadata. It progressively releases snapshot entries as facts are emitted.
func StreamFacts(
	ctx context.Context,
	repoPath string,
	repo repositoryidentity.Metadata,
	sourceRunID string,
	scopeID string,
	generationID string,
	observedAt time.Time,
	snapshot RepositorySnapshot,
	isDependency bool,
	ref string,
	recorder *StreamRecorder,
	emit func(facts.Envelope) error,
) (StreamSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if recorder != nil {
		ctx = recorder.withContext(ctx)
		recorder.recordOversizeSkips(ctx, snapshot.OversizeSkippedFiles, repo.ID, scopeID, generationID)
	}
	freshnessHint := snapshotFreshnessHint(snapshot)
	count := new(atomic.Int64)
	dropped := new(atomic.Bool)
	droppedPaths := new(scope.StreamDroppedPaths)

	ch := make(chan facts.Envelope, factStreamBuffer)
	go streamFacts(
		ctx,
		ch,
		repoPath,
		repo,
		sourceRunID,
		scopeID,
		generationID,
		observedAt,
		&snapshot,
		isDependency,
		count,
		ref,
		dropped,
		droppedPaths,
	)

	var emitErr error
	for env := range ch {
		if emitErr != nil {
			continue
		}
		if emit != nil {
			if err := emit(env); err != nil {
				emitErr = err
			}
		}
	}

	summary := StreamSummary{
		FactCount:     count.Load(),
		FreshnessHint: freshnessHint,
		StreamDropped: dropped.Load(),
		DroppedPaths:  droppedPaths.Sorted(),
	}
	return summary, emitErr
}

func streamFacts(
	ctx context.Context,
	ch chan<- facts.Envelope,
	repoPath string,
	repo repositoryidentity.Metadata,
	sourceRunID string,
	scopeID string,
	generationID string,
	observedAt time.Time,
	snapshot *RepositorySnapshot,
	isDependency bool,
	count *atomic.Int64,
	ref string,
	dropped *atomic.Bool,
	droppedPaths *scope.StreamDroppedPaths,
) {
	defer close(ch)

	w := model.NewFactStreamWriter(ch, count, ref)

	repoEnvelope := gitcontent.RepositoryFactEnvelope(
		repoPath, repo, sourceRunID, scopeID, generationID, observedAt,
		snapshot.FileCount, snapshot.ImportsMap, isDependency,
		repositoryDefaultBranch(snapshot.GitRefs),
		repositoryFactGitRefsPayload(snapshot.GitRefs),
		snapshot.Delta, snapshot.DeltaRelativePaths, snapshot.DeletedRelativePaths,
		snapshot.Reconcile,
		snapshotDeclaresEmptyScope(snapshot),
	)
	if snapshot.Delta && snapshot.DeltaIncremental {
		markDeltaIncrementalRepositoryFact(&repoEnvelope)
	}
	w.Send(repoEnvelope)

	for i, candidate := range snapshot.TerraformStateCandidates {
		w.Send(terraformStateCandidateFactEnvelope(repo.ID, scopeID, generationID, observedAt, candidate))
		snapshot.TerraformStateCandidates[i] = TerraformStateCandidate{}
	}
	snapshot.TerraformStateCandidates = nil

	tfstate.EmitTerraformStateBackendExpressionWarnings(w, repo.ID, scopeID, generationID, observedAt, snapshot.FileData)

	sourceRevisions := commitSHAByRelativePath(repoPath, snapshot)
	for i, fileData := range snapshot.FileData {
		w.Send(gitcontent.FileFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, fileData, isDependency))
		relativePath := model.RepositoryRelativePath(repoPath, model.PayloadPath(fileData, "path"))
		observability.EmitObservabilityFactsForFile(w, repoPath, repo.ID, scopeID, generationID, observedAt, fileData, sourceRevisions[relativePath])
		snapshot.FileData[i] = nil
	}
	snapshot.FileData = nil
	for _, relativePath := range snapshot.DeletedRelativePaths {
		w.Send(fileTombstoneEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, relativePath, isDependency))
	}

	gitDocumentationSourceEmitted := false
	documentationPaths := docs.DocumentationMetaRelativePaths(snapshot.DocumentationFileMetas)
	var tally contentStoreTally
	tally.lookup = contentStoreFallback(snapshot.ContentStoreFallbackRegistry)
	gitmodulesCandidates, codeownersCandidates, runtimeDeclarationCandidates := map[string]string{}, map[string]string{}, map[string]runtimedeclaration.Candidate{}
	noteUnparsedComposerCandidates(repoPath, snapshot.ComposerRuntimeUnparsed, runtimeDeclarationCandidates, dropped, droppedPaths)
	if len(snapshot.ContentFileMetas) > 0 {
		for i, meta := range snapshot.ContentFileMetas {
			body, err := streamContentBodyReadFile(filepath.Join(repoPath, filepath.FromSlash(meta.RelativePath))) // #nosec G304 -- reads indexed repo content file at a path derived from the scan target
			if err != nil {
				dropped.Store(true)
				droppedPaths.Note(meta.RelativePath)
				recordStreamDrop(ctx, identityDrop{
					Reason: telemetry.PreparseDropContentReadFailed, RepositoryID: repo.ID, ScopeID: scopeID,
					GenerationID: generationID, RelativePath: meta.RelativePath, Err: err,
				})
				snapshot.ContentFileMetas[i] = model.ContentFileMeta{}
				continue
			}
			noteComposerOrRuntimeCandidate(snapshot, runtimeDeclarationCandidates, meta.RelativePath, string(body), dropped, droppedPaths)
			body = tally.storedBytes(snapshot.ContentStores, meta.RelativePath, body)
			bodyStr := string(body)
			submodule.NoteSubmoduleCandidate(gitmodulesCandidates, meta.RelativePath, bodyStr)
			codeowners.NoteCodeownersCandidate(codeownersCandidates, meta.RelativePath, bodyStr)

			w.Send(gitcontent.ContentFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, model.ContentFileSnapshot{
				RelativePath:    meta.RelativePath,
				Body:            bodyStr,
				Digest:          meta.Digest,
				Language:        meta.Language,
				ArtifactType:    meta.ArtifactType,
				TemplateDialect: meta.TemplateDialect,
				IACRelevant:     meta.IACRelevant,
				CommitSHA:       meta.CommitSHA,
				InstallNames:    meta.InstallNames,
			}))
			catalog.EmitServiceCatalogFactsForContentFile(w, scopeID, generationID, observedAt, meta.RelativePath, bodyStr)
			image.EmitWorkflowImageEvidenceFactsForContentFile(
				w, repo.ID, scopeID, generationID, observedAt, meta.RelativePath, meta.CommitSHA, bodyStr,
			)
			if !documentationPaths[meta.RelativePath] && docs.EmitGitDocumentationFactsForContentFile(
				ctx, w, repoPath, repo, scopeID, generationID, observedAt,
				meta.RelativePath, meta.Digest, meta.CommitSHA, body, !gitDocumentationSourceEmitted,
			) {
				gitDocumentationSourceEmitted = true
			}
			snapshot.ContentFileMetas[i] = model.ContentFileMeta{}
		}
		snapshot.ContentFileMetas = nil
	} else {
		for i, fileSnapshot := range snapshot.ContentFiles {
			noteComposerOrRuntimeCandidate(snapshot, runtimeDeclarationCandidates, fileSnapshot.RelativePath, fileSnapshot.Body, dropped, droppedPaths)
			fileSnapshot.Body = tally.storedBody(snapshot.ContentStores, fileSnapshot.RelativePath, fileSnapshot.Body)
			submodule.NoteSubmoduleCandidate(gitmodulesCandidates, fileSnapshot.RelativePath, fileSnapshot.Body)
			codeowners.NoteCodeownersCandidate(codeownersCandidates, fileSnapshot.RelativePath, fileSnapshot.Body)
			w.Send(gitcontent.ContentFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, fileSnapshot))
			catalog.EmitServiceCatalogFactsForContentFile(w, scopeID, generationID, observedAt, fileSnapshot.RelativePath, fileSnapshot.Body)
			image.EmitWorkflowImageEvidenceFactsForContentFile(
				w, repo.ID, scopeID, generationID, observedAt, fileSnapshot.RelativePath, fileSnapshot.CommitSHA, fileSnapshot.Body,
			)
			if !documentationPaths[fileSnapshot.RelativePath] && docs.EmitGitDocumentationFactsForContentFile(
				ctx, w, repoPath, repo, scopeID, generationID, observedAt,
				fileSnapshot.RelativePath, fileSnapshot.Digest, fileSnapshot.CommitSHA, []byte(fileSnapshot.Body), !gitDocumentationSourceEmitted,
			) {
				gitDocumentationSourceEmitted = true
			}
			snapshot.ContentFiles[i] = model.ContentFileSnapshot{}
		}
		snapshot.ContentFiles = nil
	}
	for i, meta := range snapshot.WorkflowImageFileMetas {
		body, err := streamContentBodyReadFile(filepath.Join(repoPath, filepath.FromSlash(meta.RelativePath))) // #nosec G304 -- reads an admitted workflow path from repository discovery
		if err != nil {
			dropped.Store(true)
			droppedPaths.Note(meta.RelativePath)
			recordStreamDrop(ctx, identityDrop{
				Reason: telemetry.PreparseDropWorkflowReadFailed, RepositoryID: repo.ID, ScopeID: scopeID,
				GenerationID: generationID, RelativePath: meta.RelativePath, Err: err,
			})
			snapshot.WorkflowImageFileMetas[i] = model.ContentFileMeta{}
			continue
		}
		image.EmitWorkflowImageEvidenceFactsForContentFile(
			w, repo.ID, scopeID, generationID, observedAt, meta.RelativePath, meta.CommitSHA,
			string(tally.storedBytes(snapshot.ContentStores, meta.RelativePath, body)),
		)
		snapshot.WorkflowImageFileMetas[i] = model.ContentFileMeta{}
	}
	snapshot.WorkflowImageFileMetas = nil
	gitTreePath := strings.TrimSpace(snapshot.GitTreePath)
	if gitTreePath == "" {
		gitTreePath = repoPath
	}
	submodule.EmitSubmoduleFactsForCandidates(ctx, w, repo.ID, gitTreePath, snapshot.HeadCommitSHA, scopeID, generationID, observedAt, gitmodulesCandidates)
	codeowners.EmitCodeownersFactsForCandidates(w, repo.ID, scopeID, generationID, observedAt, codeownersCandidates)
	runtimedeclaration.EmitRuntimeDeclarationFactsForCandidates(w, repo.ID, scopeID, generationID, observedAt, runtimeDeclarationCandidates, pinSkipRecorder(ctx, repo.ID, scopeID, generationID))
	for i, meta := range snapshot.DocumentationFileMetas {
		body, ok, readErr := docs.ReadDocumentationBodyWithError(repoPath, meta.RelativePath, nil)
		if !ok {
			if readErr != nil {
				dropped.Store(true)
				droppedPaths.Note(meta.RelativePath)
				recordStreamDrop(ctx, identityDrop{
					Reason: telemetry.PreparseDropDocsBodyReadFailed, RepositoryID: repo.ID, ScopeID: scopeID,
					GenerationID: generationID, RelativePath: meta.RelativePath, Err: readErr,
				})
			}
			snapshot.DocumentationFileMetas[i] = model.ContentFileMeta{}
			continue
		}
		if docs.EmitGitDocumentationFactsForContentFile(
			ctx, w, repoPath, repo, scopeID, generationID, observedAt,
			meta.RelativePath, meta.Digest, meta.CommitSHA,
			tally.storedBytes(snapshot.ContentStores, meta.RelativePath, body),
			!gitDocumentationSourceEmitted,
		) {
			gitDocumentationSourceEmitted = true
		}
		snapshot.DocumentationFileMetas[i] = model.ContentFileMeta{}
	}
	snapshot.DocumentationFileMetas = nil
	recordContentStoreTally(ctx, &tally, repo.ID, scopeID, generationID)
	for _, relativePath := range snapshot.DeletedRelativePaths {
		w.Send(contentTombstoneEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, relativePath))
	}

	for i, entitySnapshot := range snapshot.ContentEntities {
		w.Send(gitcontent.ContentEntityFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt, entitySnapshot))
		snapshot.ContentEntities[i] = model.ContentEntitySnapshot{}
	}
	snapshot.ContentEntities = nil

	emitValueFlowFacts(&w, repoPath, repo.ID, scopeID, generationID, observedAt, snapshot)

	w.Send(rationaleMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(codeownersOwnershipFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(submodulePinFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(runtimeDeclarationProjectionFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(codeCallMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	if snapshot.Delta {
		w.Send(shellExecMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
		return
	}

	if snapshot.DataflowScanned {
		w.Send(dataflowScannedFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	}

	w.Send(workloadIdentityFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(deployableUnitCorrelationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(workloadMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(platformInfraMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(deploymentMappingFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(sqlRelationshipMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(shellExecMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(inheritanceMaterializationFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
	w.Send(codeImportRepoEdgeFactEnvelope(repoPath, repo.ID, scopeID, generationID, observedAt))
}

var streamContentBodyReadFile = shared.ReadFileCapped
