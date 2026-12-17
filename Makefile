SHELL := /bin/bash

export API_HOST ?= api.cast.ai
export API_TAGS ?= ExternalClusterAPI,PoliciesAPI,NodeConfigurationAPI,NodeTemplatesAPI,AuthTokenAPI,ScheduledRebalancingAPI,InventoryAPI,UsersAPI,OperationsAPI,EvictorAPI,SSOAPI,CommitmentsAPI,WorkloadOptimizationAPI,ServiceAccountsAPI,RbacServiceAPI,RuntimeSecurityAPI,AllocationGroupAPI
export SWAGGER_LOCATION ?= https://$(API_HOST)/v1/spec/openapi.json

#  To add a new SDK, add a line here in the format: package_name:ApiTagName:spec_location
SDK_SPECS := \
	cluster_autoscaler:HibernationSchedulesAPI:https://$(API_HOST)/spec/cluster-autoscaler/openapi.yaml \
	cluster_autoscaler_v2:AutoscalingHealthIndicatorsAPI,AutoscalingWatchdogAPI,ClusterAdvisorAPI,HibernationJobsAPI,HibernationSchedulesAPI,NodeTemplatesAPI,PoliciesV2API,RebalancingConfigAPI:https://$(API_HOST)/spec/cluster-autoscaler/openapi.yaml \
	notifications:NotificationAPI:https://$(API_HOST)/v1/spec/openapi.json \
	organization_management:EnterpriseAPI,SettingsAPI,SSOEmailDomainAPI:https://$(API_HOST)/spec/organization-management/openapi.yaml \
	patching_engine:PodMutationsAPI:https://$(API_HOST)/spec/patching-engine/openapi.yaml

OMNI_SDK_SPECS := \
	omni:EdgeLocationsAPI,ClustersAPI,EdgeConfigurationsAPI:https://$(API_HOST)/spec/omni/openapi.yaml

default: help

.PHONY: help
help:
	@echo "Usage: make <target>"
	@echo ""
	@echo "Development:"
	@echo "  build                        Generate SDK, docs, and build the provider binary"
	@echo "  lint                         Run golangci-lint"
	@echo "  format-tf                    Format Terraform example files"
	@echo ""
	@echo "Code generation:"
	@echo "  generate-sdk                 Generate main SDK client from API spec"
	@echo "  generate-omni-sdk            Generate Omni SDK client"
	@echo "  generate-docs                Generate Terraform provider documentation"
	@echo "  generate-all                 Run generate-sdk and generate-docs"
	@echo ""
	@echo "Testing:"
	@echo "  test                         Run unit tests (excludes e2e)"
	@echo "  testacc-eks                  Run EKS acceptance tests (requires TF_ACC creds)"
	@echo "  testacc-gke                  Run GKE acceptance tests (requires TF_ACC creds)"
	@echo "  testacc-aks                  Run AKS acceptance tests (requires TF_ACC creds)"
	@echo "  testacc-cloud-agnostic       Run cloud-agnostic acceptance tests"
	@echo ""
	@echo "Terraform examples:"
	@echo "  validate-terraform-examples  Validate all Terraform examples"
	@echo "  plan-terraform-example       Plan a single example (EXAMPLE_DIR=examples/...)"
	@echo ""
	@echo "Configuration:"
	@echo "  API_HOST=$(API_HOST)"
	@echo "  SWAGGER_LOCATION=$(SWAGGER_LOCATION)"

.PHONY: format-tf
format-tf:
	terraform fmt -recursive -list=false

.PHONY: generate-sdk
generate-sdk:
	@echo "==> Generating main sdk client"
	$(MAKE) generate-sdk-new SPECS="$(SDK_SPECS)"
	go generate castai/sdk/generate.go

.PHONY: generate-omni-sdk
generate-omni-sdk:
	@echo "==> Generating omni sdk client"
	$(MAKE) generate-sdk-new SPECS="$(OMNI_SDK_SPECS)"

.PHONY: generate-sdk-new
# Internal target: run oapi-codegen for the given SPECS variable.
# Not meant to be called directly; use generate-sdk or generate-omni-sdk.
# All packages share castai/sdk/codegen/types.cfg.yaml (always-prefix-enum-values)
# and pass their package name via the -package flag.
generate-sdk-new:
	@echo "==> Generating api sdk clients"
	@go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.4.1
	@go install github.com/golang/mock/mockgen
	@cd castai/sdk && for spec in $(SPECS); do \
		IFS=':' read -r pkg tag loc <<< "$$spec"; \
		[ -z "$$pkg" ] && continue; \
		echo "generating sdk for: $$tag from $$loc"; \
		mkdir -p $$pkg/mock && \
		oapi-codegen -config codegen/types.cfg.yaml -package $$pkg -o $$pkg/api.gen.go -include-tags $$tag $$loc && \
		oapi-codegen -o $$pkg/client.gen.go -templates codegen/templates -generate client -include-tags $$tag -package $$pkg $$loc && \
		mockgen -source $$pkg/client.gen.go -destination $$pkg/mock/client.go . ClientInterface ClientWithResponsesInterface; \
	done

# The following command also rewrites existing documentation
.PHONY: generate-docs
generate-docs:
	go install github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs@v0.25.0
	tfplugindocs generate --rendered-provider-name "CAST AI" --ignore-deprecated --provider-name terraform-provider-castai

.PHONY: generate-all
generate-all: generate-sdk generate-docs

.PHONY: build
build: generate-sdk
build: generate-docs
build:
	@echo "==> Building terraform-provider-castai"
	go build

.PHONY: lint
lint:
	@echo "==> Running lint"
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@latest
	golangci-lint run

.PHONY: test
test: build
	@echo "==> Running tests"
	go test $$(go list ./... | grep -v vendor/ | grep -v e2e)  -timeout=1m -parallel=4

.PHONY: testacc-eks
testacc-eks: build
	@echo "==> Running EKS acceptance tests"
	TF_ACC=1 go test ./castai/... '-run=^TestAccEKS_' -v -timeout 50m

.PHONY: testacc-gke
testacc-gke: build
	@echo "==> Running GKE acceptance tests"
	TF_ACC=1 go test ./castai/... '-run=^TestAccGKE_' -v -timeout 50m

.PHONY: testacc-aks
testacc-aks: build
	@echo "==> Running AKS acceptance tests"
	TF_ACC=1 go test ./castai/... '-run=^TestAccAKS_' -v -timeout 50m

.PHONY: testacc-cloud-agnostic
testacc-cloud-agnostic: build
	@echo "==> Running cloud agnostic acceptance tests"
	TF_ACC=1 go test ./castai/... '-run=^TestAccCloudAgnostic_' -v -timeout 50m

.PHONY: validate-terraform-examples
validate-terraform-examples:
	@.ci/scripts/validate-examples.sh

.PHONY: plan-terraform-example
plan-terraform-example:
	@if [ -z "$(EXAMPLE_DIR)" ]; then \
		echo "Error: EXAMPLE_DIR is required. Usage: make plan-terraform-example EXAMPLE_DIR=examples/.../..."; \
		exit 1; \
	fi
	@.ci/scripts/plan-example.sh "$(EXAMPLE_DIR)"
