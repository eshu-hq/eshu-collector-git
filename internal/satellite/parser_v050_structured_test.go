// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

// createStructuredParserGitRepo builds a deterministic Git repository with one
// file per eshu-parser v0.5.0 structured extractor: Terraform module and
// .tfvars inputs, Docker Compose, ArgoCD Application and ApplicationSet,
// Helm Chart and values, a Jenkinsfile, an Ansible playbook, and a Salt
// master config.
func createStructuredParserGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-b", "main")
	files := map[string]string{
		"infra/main.tf": `
module "orders_service" {
  source   = "git::https://github.com/acme/tf-modules.git//ecs-service?ref=v1.2.0"
  app_repo = "acme/orders-api"
  app_name = "orders"
}
`,
		"infra/prod.auto.tfvars": `
aws_region  = "us-east-1"
environment = "prod"
app_name    = "orders"
`,
		"deploy/docker-compose.yml": `
services:
  web:
    image: ghcr.io/acme/orders-web:1.4.0
    depends_on:
      - db
  db:
    image: postgres:16
`,
		"argocd/orders-app.yaml": `
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: orders
  namespace: argocd
spec:
  project: default
  source:
    repoURL: https://github.com/acme/orders-deploy.git
    targetRevision: main
    path: overlays/prod
  destination:
    server: https://kubernetes.default.svc
    namespace: orders
`,
		"argocd/orders-appset.yaml": `
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: orders-envs
  namespace: argocd
spec:
  generators:
    - git:
        repoURL: https://github.com/acme/orders-deploy.git
        revision: main
        directories:
          - path: envs/*
  template:
    metadata:
      name: orders-{{path.basename}}
    spec:
      project: default
      source:
        repoURL: https://github.com/acme/orders-deploy.git
        targetRevision: main
        path: "{{path}}"
      destination:
        server: https://kubernetes.default.svc
        namespace: orders
`,
		"charts/orders/Chart.yaml": `
apiVersion: v2
name: orders
version: 0.1.0
dependencies:
  - name: postgresql
    version: 15.2.0
    repository: https://charts.bitnami.com/bitnami
`,
		"charts/orders/values.yaml": `
replicaCount: 2
image:
  repository: ghcr.io/acme/orders-web
  tag: "1.4.0"
`,
		"Jenkinsfile": `
@Library('acme-shared@v2') _
pipeline {
  agent any
  stages {
    stage('Deploy') {
      steps {
        sh 'git clone https://github.com/acme/orders-deploy.git'
      }
    }
  }
}
`,
		"ansible/playbooks/site.yml": `
- hosts: web
  roles:
    - role: orders_web
    - role: nginx
      src: https://github.com/acme/ansible-role-nginx.git
  tasks:
    - name: install
      ansible.builtin.package:
        name: curl
        state: present
`,
		"salt/master.yml": `
gitfs_remotes:
  - https://github.com/acme/salt-formula.git
fileserver_backend:
  - gitfs
`,
		"kustomize/base/kustomization.yaml": `
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - deployment.yaml
images:
  - name: ghcr.io/acme/orders-web
    newTag: "1.4.0"
`,
		".github/workflows/ci.yml": `
name: ci
on: push
jobs:
  deploy:
    uses: acme/deploy-workflows/.github/workflows/deploy.yml@v1
`,
		"crossplane/provider.yaml": `
apiVersion: pkg.crossplane.io/v1
kind: Provider
metadata:
  name: provider-aws
spec:
  package: xpkg.upbound.io/upbound/provider-aws:v1.0.0
`,
		"README.md": "# Orders\n",
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	runGitFixture(t, dir, "add", "-A")
	runGitFixture(t, dir, "commit", "-m", "structured parser fixture")
	return dir
}

// TestParserV050StructuredBucketsFlowThroughRealCollectionPipeline proves the
// structured parsed_file_data buckets eshu-parser v0.5.0 adds (Terraform repo
// references and tfvars scalars, Docker Compose services, ArgoCD
// Application/ApplicationSet rows, Jenkins shared-library references, Ansible
// role references, and Salt gitfs remotes) survive discovery, parsing, and
// emission. The buckets ride on "file" facts: "content" facts carry only the
// body, digest, and metadata, so the assertions read file facts and separately
// require a content fact for every file.
func TestParserV050StructuredBucketsFlowThroughRealCollectionPipeline(t *testing.T) {
	t.Parallel()

	repoDir := createStructuredParserGitRepo(t)
	contract := contractFromManifest(t)
	const remoteURL = "https://github.com/acme/orders.git"
	repoMeta, err := repositoryidentity.MetadataFor("orders", repoDir, remoteURL)
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}

	facts, _, terminal, _, _ := runStreamCollect(t, makeClaim("scope:v050", "gen-v050"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": remoteURL,
	})
	if terminal.State != "complete" {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}

	filePrefix := "file:" + repoMeta.ID + ":"
	contentPrefix := "content:" + repoMeta.ID + ":"
	parsedByPath := map[string]map[string]any{}
	contentPaths := map[string]bool{}
	for _, fact := range facts {
		switch fact.Kind {
		case "file":
			parsed, _ := fact.Payload["parsed_file_data"].(map[string]any)
			parsedByPath[strings.TrimPrefix(fact.StableKey, filePrefix)] = parsed
		case "content":
			if _, has := fact.Payload["parsed_file_data"]; has {
				t.Errorf("content fact %s unexpectedly carries parsed_file_data", fact.StableKey)
			}
			contentPaths[strings.TrimPrefix(fact.StableKey, contentPrefix)] = true
		}
	}

	wants := []struct {
		path   string
		bucket string
		// contains lists substrings the JSON-encoded bucket must include.
		contains []string
	}{
		{"infra/main.tf", "terraform_repo_references", []string{"acme/orders-api"}},
		{"infra/main.tf", "terraform_runtime_service_modules", []string{"orders_service"}},
		{"infra/prod.auto.tfvars", "tfvars_scalar_values", []string{"aws_region", "us-east-1"}},
		{"deploy/docker-compose.yml", "docker_compose_services", []string{"web", "ghcr.io/acme/orders-web:1.4.0"}},
		{"argocd/orders-app.yaml", "argocd_applications", []string{"orders", "overlays/prod"}},
		{"argocd/orders-appset.yaml", "argocd_applicationsets", []string{"orders-envs"}},
		{"Jenkinsfile", "shared_library_references", []string{"acme-shared", "v2"}},
		{"Jenkinsfile", "github_repositories", []string{"acme/orders-deploy"}},
		{"ansible/playbooks/site.yml", "ansible_role_references", []string{"orders_web"}},
		{"ansible/playbooks/site.yml", "ansible_metadata", nil},
		{"salt/master.yml", "salt_gitfs_remotes", []string{"github.com/acme/salt-formula.git"}},
		{"kustomize/base/kustomization.yaml", "kustomize_overlays", []string{"deployment.yaml"}},
		{".github/workflows/ci.yml", "github_actions_references", []string{"acme/deploy-workflows"}},
		{"crossplane/provider.yaml", "crossplane_packages", []string{"provider-aws"}},
		{"charts/orders/Chart.yaml", "helm_charts", []string{"orders", "postgresql"}},
		{"charts/orders/values.yaml", "config_params", []string{"replicaCount", "ghcr.io/acme/orders-web"}},
	}
	for _, want := range wants {
		parsed, ok := parsedByPath[want.path]
		if !ok {
			t.Errorf("missing file fact for %q (saw %v)", want.path, sortedKeys(parsedByPath))
			continue
		}
		if !contentPaths[want.path] {
			t.Errorf("missing content fact for %q", want.path)
		}
		raw, marshalErr := json.Marshal(parsed[want.bucket])
		if marshalErr != nil {
			t.Fatalf("marshal %s.%s: %v", want.path, want.bucket, marshalErr)
		}
		rendered := string(raw)
		if rendered == "null" || rendered == "[]" || rendered == "{}" {
			t.Errorf("%s parsed_file_data[%q] is empty", want.path, want.bucket)
			continue
		}
		for _, sub := range want.contains {
			if !strings.Contains(rendered, sub) {
				t.Errorf("%s parsed_file_data[%q] = %s, missing %q", want.path, want.bucket, rendered, sub)
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
