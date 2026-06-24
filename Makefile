BINARY        := fn
OPERATOR      := kube-fn-operator
GATEWAY       := kube-fn-gateway

MODULE        := github.com/manmohanmirkar123/kube-fn
VERSION       ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "dev")
COMMIT        := $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
DATE          := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
  -X $(MODULE)/internal/version.Version=$(VERSION) \
  -X $(MODULE)/internal/version.Commit=$(COMMIT) \
  -X $(MODULE)/internal/version.Date=$(DATE)

GO        := go
GOFLAGS   :=
IMAGE_REPO     ?= ghcr.io/kube-fn/kube-fn
LOCAL_REGISTRY ?= localhost:5001
LOCAL_IMAGE_TAG ?= dev
CLUSTER   ?= kube-fn-dev
NAMESPACE ?= fn-system

.PHONY: all build build-all test lint vet fmt \
        docker-build docker-push \
        helm-lint helm-package \
        kind-up kind-down kind-load \
        minikube-up minikube-reset minikube-down minikube-load \
        deploy undeploy \
        generate manifests \
        clean help

all: build

## ── Build ────────────────────────────────────────────────────────────────────

build: ## Build fn CLI for the current OS/arch
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/fn

build-operator: ## Build the operator binary
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/$(OPERATOR) ./controller/cmd/manager

build-gateway: ## Build the gateway binary
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o bin/$(GATEWAY) ./gateway/cmd

build-all: build build-operator build-gateway ## Build all binaries

## ── Test & Lint ──────────────────────────────────────────────────────────────

test: ## Run unit tests
	$(GO) test ./... -race -count=1

test-cover: ## Run tests with coverage report
	$(GO) test ./... -race -count=1 -coverprofile=coverage.out
	$(GO) tool cover -html=coverage.out -o coverage.html

lint: ## Run golangci-lint
	golangci-lint run ./...

vet: ## Run go vet
	$(GO) vet ./...

fmt: ## Format source code
	$(GO) fmt ./...

## ── Docker ───────────────────────────────────────────────────────────────────

docker-build: ## Build all Docker images (multi-arch via buildx)
	docker buildx build --platform linux/amd64,linux/arm64 \
	  -t $(IMAGE_REPO)/operator:$(VERSION) \
	  -f controller/Dockerfile .
	docker buildx build --platform linux/amd64,linux/arm64 \
	  -t $(IMAGE_REPO)/gateway:$(VERSION) \
	  -f gateway/Dockerfile .

docker-push: docker-build ## Build and push Docker images
	docker push $(IMAGE_REPO)/operator:$(VERSION)
	docker push $(IMAGE_REPO)/gateway:$(VERSION)

kind-load: build-operator build-gateway ## Load local images into the kind cluster
	docker build -t $(IMAGE_REPO)/operator:dev -f controller/Dockerfile .
	docker build -t $(IMAGE_REPO)/gateway:dev -f gateway/Dockerfile .
	kind load docker-image $(IMAGE_REPO)/operator:dev --name $(CLUSTER)
	kind load docker-image $(IMAGE_REPO)/gateway:dev --name $(CLUSTER)

## ── Helm ─────────────────────────────────────────────────────────────────────

helm-lint: ## Lint the Helm chart
	helm lint helm/kube-fn

helm-package: ## Package the Helm chart
	helm package helm/kube-fn --destination dist/

helm-template: ## Render templates for inspection
	helm template kube-fn helm/kube-fn \
	  --namespace $(NAMESPACE) \
	  --set installCRDs=true

## ── Local Dev Cluster ────────────────────────────────────────────────────────

kind-up: ## Create local kind cluster and install kube-fn
	bash hack/local-dev.sh

kind-reset: ## Destroy and recreate the kind cluster
	bash hack/local-dev.sh --reset

kind-down: ## Destroy the kind cluster
	kind delete cluster --name $(CLUSTER)

## ── Minikube Dev Cluster ─────────────────────────────────────────────────────

minikube-up: ## Create minikube cluster and install kube-fn
	bash hack/minikube-dev.sh

minikube-reset: ## Destroy and recreate the minikube cluster
	bash hack/minikube-dev.sh --reset

minikube-down: ## Delete the minikube cluster
	minikube delete -p $(CLUSTER)

minikube-load: ## Build images and reload them into the running minikube cluster
	docker build -t kube-fn/operator:dev -f controller/Dockerfile .
	docker build -t kube-fn/gateway:dev  -f gateway/Dockerfile .
	minikube image load kube-fn/operator:dev -p $(CLUSTER)
	minikube image load kube-fn/gateway:dev  -p $(CLUSTER)

## ── Deploy ───────────────────────────────────────────────────────────────────

deploy: ## Install / upgrade kube-fn via Helm (uses local registry images for kind dev)
	helm dependency build helm/kube-fn
	helm upgrade --install kube-fn helm/kube-fn \
	  --namespace $(NAMESPACE) --create-namespace \
	  --set installCRDs=true \
	  --set "operator.image.repository=$(LOCAL_REGISTRY)/kube-fn/operator" \
	  --set "operator.image.tag=$(LOCAL_IMAGE_TAG)" \
	  --set "operator.image.pullPolicy=Always" \
	  --set "gateway.image.repository=$(LOCAL_REGISTRY)/kube-fn/gateway" \
	  --set "gateway.image.tag=$(LOCAL_IMAGE_TAG)" \
	  --set "gateway.image.pullPolicy=Always" \
	  --set "builder.registry.pushHost=kind-registry:5000" \
	  --set "builder.registry.pullHost=$(LOCAL_REGISTRY)" \
	  --wait --timeout 10m

undeploy: ## Uninstall kube-fn
	helm uninstall kube-fn --namespace $(NAMESPACE) || true
	kubectl delete namespace $(NAMESPACE) --ignore-not-found

## ── Code Generation ──────────────────────────────────────────────────────────

generate: ## Run go generate (deepcopy, mocks, etc.)
	$(GO) generate ./...

manifests: ## Re-generate deploy/crds/*.yaml from Go types (requires controller-gen)
	controller-gen crd:trivialVersions=true,crdVersions=v1 \
	  paths="./pkg/apis/..." \
	  output:crd:artifacts:config=deploy/crds

## ── Utilities ────────────────────────────────────────────────────────────────

clean: ## Remove build artifacts
	rm -rf bin/ dist/ coverage.out coverage.html

goreleaser-snapshot: ## Test goreleaser config (no publish)
	goreleaser release --snapshot --clean

help: ## Show this help message
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) \
	  | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'
