#!/usr/bin/env bash
# local-dev.sh — spin up a full kube-fn development environment using kind
#
# Prerequisites: kind, kubectl, helm, docker (or podman)
# Usage: ./hack/local-dev.sh [--reset]

set -euo pipefail

CLUSTER_NAME="kube-fn-dev"
REGISTRY_NAME="kind-registry"
REGISTRY_PORT="5001"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
NAMESPACE="fn-system"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'; NC='\033[0m'
info()    { echo -e "${CYAN}[info]${NC}  $*"; }
success() { echo -e "${GREEN}[ok]${NC}    $*"; }
warn()    { echo -e "${YELLOW}[warn]${NC}  $*"; }
die()     { echo -e "${RED}[error]${NC} $*" >&2; exit 1; }

check_prereqs() {
  for cmd in kind kubectl helm docker; do
    command -v "$cmd" >/dev/null 2>&1 || die "Required tool not found: $cmd"
  done
}

start_registry() {
  if docker inspect "$REGISTRY_NAME" >/dev/null 2>&1; then
    info "Local registry already running"
    return
  fi
  info "Starting local container registry on localhost:${REGISTRY_PORT}"
  docker run -d --restart=always -p "127.0.0.1:${REGISTRY_PORT}:5000" \
    --name "$REGISTRY_NAME" registry:2
}

create_cluster() {
  if kind get clusters 2>/dev/null | grep -q "^${CLUSTER_NAME}$"; then
    if [[ "${1:-}" == "--reset" ]]; then
      info "Deleting existing cluster ${CLUSTER_NAME}"
      kind delete cluster --name "$CLUSTER_NAME"
    else
      info "Cluster ${CLUSTER_NAME} already exists — skipping creation"
      return
    fi
  fi

  info "Creating kind cluster: ${CLUSTER_NAME}"
  kind create cluster \
    --name "$CLUSTER_NAME" \
    --config "${SCRIPT_DIR}/kind-config.yaml" \
    --wait 120s
  success "Cluster ready"
}

connect_registry() {
  if docker network inspect kind >/dev/null 2>&1; then
    if ! docker network inspect kind | grep -q "$REGISTRY_NAME"; then
      docker network connect kind "$REGISTRY_NAME" 2>/dev/null || true
    fi
  fi

  # Teach the cluster about the local registry
  kubectl apply -f - <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: local-registry-hosting
  namespace: kube-public
data:
  localRegistryHosting.v1: |
    host: "localhost:${REGISTRY_PORT}"
    help: "https://kind.sigs.k8s.io/docs/user/local-registry/"
EOF
}

install_nginx_ingress() {
  info "Installing ingress-nginx"
  helm upgrade --install ingress-nginx ingress-nginx \
    --repo https://kubernetes.github.io/ingress-nginx \
    --namespace ingress-nginx --create-namespace \
    --set controller.hostPort.enabled=true \
    --set controller.service.type=NodePort \
    --wait --timeout 120s
  success "ingress-nginx ready"
  kubectl delete validatingwebhookconfiguration ingress-nginx-admission --ignore-not-found
}

install_cert_manager() {
  info "Installing cert-manager"
  helm upgrade --install cert-manager cert-manager \
    --repo https://charts.jetstack.io \
    --namespace cert-manager --create-namespace \
    --set installCRDs=true \
    --wait --timeout 120s

  # Self-signed ClusterIssuer for local dev
  kubectl apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: selfsigned
spec:
  selfSigned: {}
EOF
  success "cert-manager ready"
}

install_keda() {
  info "Installing KEDA"
  helm upgrade --install keda keda \
    --repo https://kedacore.github.io/charts \
    --namespace keda --create-namespace \
    --wait --timeout 5m
  success "KEDA ready"
}

install_keda_http_addon() {
  info "Installing KEDA HTTP add-on"
  helm upgrade --install keda-http-add-on keda-add-ons-http \
    --repo https://kedacore.github.io/charts \
    --namespace keda --create-namespace \
    --wait --timeout 5m
  success "KEDA HTTP add-on ready"
}

build_and_load_images() {
  local image_repo="localhost:${REGISTRY_PORT}/kube-fn"

  info "Building operator image"
  docker build -t "${image_repo}/operator:dev" -f "${REPO_ROOT}/controller/Dockerfile" "${REPO_ROOT}"

  info "Building gateway image"
  docker build -t "${image_repo}/gateway:dev" -f "${REPO_ROOT}/gateway/Dockerfile" "${REPO_ROOT}"

  info "Pushing images to local registry"
  docker push "${image_repo}/operator:dev"
  docker push "${image_repo}/gateway:dev"
}

install_kube_fn() {
  local image_repo="localhost:${REGISTRY_PORT}/kube-fn"

  info "Installing kube-fn (Helm chart)"
  helm repo add jetstack https://charts.jetstack.io 2>/dev/null || true
  helm repo add kedacore https://kedacore.github.io/charts 2>/dev/null || true
  helm repo update
  helm dependency build "${REPO_ROOT}/helm/kube-fn"
  helm upgrade --install kube-fn "${REPO_ROOT}/helm/kube-fn" \
    --namespace "$NAMESPACE" --create-namespace \
    --set installCRDs=true \
    --set "operator.image.repository=${image_repo}/operator" \
    --set "operator.image.tag=dev" \
    --set "operator.image.pullPolicy=Always" \
    --set "gateway.image.repository=${image_repo}/gateway" \
    --set "gateway.image.tag=dev" \
    --set "gateway.image.pullPolicy=Always" \
    --set "builder.registry.url=localhost:${REGISTRY_PORT}" \
    --set httpAddOn.enabled=true \
    --set gateway.ingress.enabled=true \
    --set "gateway.ingress.hosts[0].host=fn.localhost" \
    --set "gateway.ingress.hosts[0].paths[0].path=/" \
    --set "gateway.ingress.hosts[0].paths[0].pathType=Prefix" \
    --set global.clusterDomain=localhost \
    --wait --timeout 10m
  success "kube-fn installed in namespace ${NAMESPACE}"
}

print_summary() {
  echo ""
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo -e "${GREEN}  kube-fn local dev environment is ready!${NC}"
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo ""
  echo "  Cluster:   ${CLUSTER_NAME}"
  echo "  Registry:  localhost:${REGISTRY_PORT}"
  echo "  Gateway:   http://localhost:80  (via ingress-nginx)"
  echo ""
  echo "  Configure the CLI:"
  echo "    fn config set api-server http://localhost:80"
  echo ""
  echo "  Deploy a sample function:"
  echo "    cd examples/hello-python"
  echo "    fn deploy"
  echo ""
  echo "  Watch operator logs:"
  echo "    kubectl -n ${NAMESPACE} logs -l app.kubernetes.io/component=operator -f"
  echo ""
}

# ── main ──────────────────────────────────────────────────────────────────────
check_prereqs
start_registry
create_cluster "${1:-}"
connect_registry
install_nginx_ingress
install_cert_manager
install_keda
install_keda_http_addon
build_and_load_images
install_kube_fn
print_summary
