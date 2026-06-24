#!/usr/bin/env bash
# onprem-deploy.sh — deploy kube-fn onto an existing on-premise Kubernetes cluster
#
# Prerequisites: kubectl (pointing at your cluster), helm, docker
#
# Usage:
#   ./hack/onprem-deploy.sh \
#     --registry      registry.example.com       \  # registry nodes can pull from
#     --registry-user myuser                      \
#     --registry-pass mypassword                  \
#     --gateway-host  fn.example.com              \
#     --version       0.1.0                       \
#     [--cluster-issuer letsencrypt-prod]         \  # default: selfsigned
#     [--skip-ingress]                            \  # if ingress-nginx already installed
#     [--skip-cert-manager]                       \  # if cert-manager already installed
#     [--skip-keda]                               \  # if KEDA already installed
#     [--skip-build]                              \  # skip docker build+push

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
NAMESPACE="fn-system"

# ── defaults ──────────────────────────────────────────────────────────────────
REGISTRY=""
REGISTRY_USER=""
REGISTRY_PASS=""
GATEWAY_HOST=""
VERSION=""
CLUSTER_ISSUER="selfsigned"
SKIP_INGRESS=false
SKIP_CERT_MANAGER=false
SKIP_KEDA=false
SKIP_KEDA_HTTP_ADDON=false
SKIP_BUILD=false

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'; NC='\033[0m'
info()    { echo -e "${CYAN}[info]${NC}  $*"; }
success() { echo -e "${GREEN}[ok]${NC}    $*"; }
warn()    { echo -e "${YELLOW}[warn]${NC}  $*"; }
die()     { echo -e "${RED}[error]${NC} $*" >&2; exit 1; }

usage() {
  grep '^#' "$0" | sed 's/^# \{0,1\}//' | head -20
  exit 1
}

# ── arg parsing ───────────────────────────────────────────────────────────────
while [[ $# -gt 0 ]]; do
  case "$1" in
    --registry)        REGISTRY="$2";       shift 2 ;;
    --registry-user)   REGISTRY_USER="$2";  shift 2 ;;
    --registry-pass)   REGISTRY_PASS="$2";  shift 2 ;;
    --gateway-host)    GATEWAY_HOST="$2";   shift 2 ;;
    --version)         VERSION="$2";        shift 2 ;;
    --cluster-issuer)  CLUSTER_ISSUER="$2"; shift 2 ;;
    --skip-ingress)         SKIP_INGRESS=true;          shift ;;
    --skip-cert-manager)    SKIP_CERT_MANAGER=true;     shift ;;
    --skip-keda)            SKIP_KEDA=true;             shift ;;
    --skip-keda-http-addon) SKIP_KEDA_HTTP_ADDON=true;  shift ;;
    --skip-build)           SKIP_BUILD=true;            shift ;;
    -h|--help)         usage ;;
    *) die "Unknown argument: $1" ;;
  esac
done

[[ -n "$REGISTRY" ]]     || die "--registry is required"
[[ -n "$GATEWAY_HOST" ]] || die "--gateway-host is required"
[[ -n "$VERSION" ]]      || die "--version is required"

OPERATOR_IMAGE="${REGISTRY}/kube-fn/operator:${VERSION}"
GATEWAY_IMAGE="${REGISTRY}/kube-fn/gateway:${VERSION}"

# ── preflight ─────────────────────────────────────────────────────────────────
check_prereqs() {
  for cmd in kubectl helm docker; do
    command -v "$cmd" >/dev/null 2>&1 || die "Required tool not found: $cmd"
  done
  kubectl cluster-info >/dev/null 2>&1 || die "kubectl cannot reach the cluster — check your kubeconfig"
  info "Connected to: $(kubectl config current-context)"
}

# ── ingress-nginx ─────────────────────────────────────────────────────────────
install_ingress() {
  if [[ "$SKIP_INGRESS" == "true" ]]; then
    info "Skipping ingress-nginx (--skip-ingress)"
    return
  fi
  info "Installing ingress-nginx"
  helm upgrade --install ingress-nginx ingress-nginx \
    --repo https://kubernetes.github.io/ingress-nginx \
    --namespace ingress-nginx --create-namespace \
    --set controller.service.type=LoadBalancer \
    --wait --timeout 5m
  success "ingress-nginx ready"
}

# ── cert-manager ──────────────────────────────────────────────────────────────
install_cert_manager() {
  if [[ "$SKIP_CERT_MANAGER" == "true" ]]; then
    info "Skipping cert-manager (--skip-cert-manager)"
    return
  fi
  info "Installing cert-manager"
  helm upgrade --install cert-manager cert-manager \
    --repo https://charts.jetstack.io \
    --namespace cert-manager --create-namespace \
    --set installCRDs=true \
    --wait --timeout 3m

  if [[ "$CLUSTER_ISSUER" == "selfsigned" ]]; then
    info "Creating selfsigned ClusterIssuer"
    kubectl apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: selfsigned
spec:
  selfSigned: {}
EOF
  else
    warn "Using ClusterIssuer '${CLUSTER_ISSUER}' — make sure it already exists in the cluster"
  fi
  success "cert-manager ready"
}

# ── KEDA ──────────────────────────────────────────────────────────────────────
install_keda() {
  if [[ "$SKIP_KEDA" == "true" ]]; then
    info "Skipping KEDA (--skip-keda)"
    return
  fi
  info "Installing KEDA"
  helm upgrade --install keda keda \
    --repo https://kedacore.github.io/charts \
    --namespace keda --create-namespace \
    --wait --timeout 5m
  success "KEDA ready"
}

install_keda_http_addon() {
  if [[ "$SKIP_KEDA_HTTP_ADDON" == "true" ]]; then
    info "Skipping KEDA HTTP add-on (--skip-keda-http-addon)"
    return
  fi
  info "Installing KEDA HTTP add-on"
  helm upgrade --install keda-http-add-on keda-add-ons-http \
    --repo https://kedacore.github.io/charts \
    --namespace keda --create-namespace \
    --wait --timeout 5m
  success "KEDA HTTP add-on ready"
}

# ── build & push ──────────────────────────────────────────────────────────────
build_and_push() {
  if [[ "$SKIP_BUILD" == "true" ]]; then
    info "Skipping build (--skip-build) — images must already exist in registry"
    return
  fi

  info "Building operator image → ${OPERATOR_IMAGE}"
  docker build -t "${OPERATOR_IMAGE}" -f "${REPO_ROOT}/controller/Dockerfile" "${REPO_ROOT}"

  info "Building gateway image → ${GATEWAY_IMAGE}"
  docker build -t "${GATEWAY_IMAGE}" -f "${REPO_ROOT}/gateway/Dockerfile" "${REPO_ROOT}"

  if [[ -n "$REGISTRY_USER" && -n "$REGISTRY_PASS" ]]; then
    info "Logging in to ${REGISTRY}"
    echo "$REGISTRY_PASS" | docker login "$REGISTRY" -u "$REGISTRY_USER" --password-stdin
  fi

  info "Pushing images"
  docker push "${OPERATOR_IMAGE}"
  docker push "${GATEWAY_IMAGE}"
  success "Images pushed"
}

# ── registry pull secret ───────────────────────────────────────────────────────
create_registry_secret() {
  if [[ -z "$REGISTRY_USER" || -z "$REGISTRY_PASS" ]]; then
    warn "No --registry-user/--registry-pass provided — skipping registry secret creation"
    warn "If your registry requires auth, create 'fn-registry-credentials' manually:"
    warn "  kubectl create secret docker-registry fn-registry-credentials \\"
    warn "    -n ${NAMESPACE} --docker-server=${REGISTRY} \\"
    warn "    --docker-username=<user> --docker-password=<token>"
    return
  fi

  info "Creating registry credentials secret in ${NAMESPACE}"
  kubectl create namespace "$NAMESPACE" --dry-run=client -o yaml | kubectl apply -f -
  kubectl create secret docker-registry fn-registry-credentials \
    --namespace "$NAMESPACE" \
    --docker-server="$REGISTRY" \
    --docker-username="$REGISTRY_USER" \
    --docker-password="$REGISTRY_PASS" \
    --dry-run=client -o yaml | kubectl apply -f -
  success "Registry secret ready"
}

# ── kube-fn helm install ───────────────────────────────────────────────────────
install_kube_fn() {
  info "Installing kube-fn v${VERSION}"
  helm repo add jetstack  https://charts.jetstack.io        2>/dev/null || true
  helm repo add kedacore  https://kedacore.github.io/charts 2>/dev/null || true
  helm repo update
  helm dependency build "${REPO_ROOT}/helm/kube-fn"

  helm upgrade --install kube-fn "${REPO_ROOT}/helm/kube-fn" \
    --namespace "$NAMESPACE" --create-namespace \
    --set installCRDs=true \
    --set "operator.image.repository=${REGISTRY}/kube-fn/operator" \
    --set "operator.image.tag=${VERSION}" \
    --set "gateway.image.repository=${REGISTRY}/kube-fn/gateway" \
    --set "gateway.image.tag=${VERSION}" \
    --set "builder.registry.url=${REGISTRY}" \
    --set "builder.registry.pushHost=${REGISTRY}" \
    --set "builder.registry.pullHost=${REGISTRY}" \
    --set "builder.registry.credentialsSecret=fn-registry-credentials" \
    --set httpAddOn.enabled=true \
    --set "gateway.ingress.enabled=true" \
    --set "gateway.ingress.annotations.cert-manager\\.io/cluster-issuer=${CLUSTER_ISSUER}" \
    --set "gateway.ingress.hosts[0].host=${GATEWAY_HOST}" \
    --set "gateway.ingress.hosts[0].paths[0].path=/" \
    --set "gateway.ingress.hosts[0].paths[0].pathType=Prefix" \
    --set "gateway.ingress.tls[0].secretName=fn-gateway-tls" \
    --set "gateway.ingress.tls[0].hosts[0]=${GATEWAY_HOST}" \
    --wait --timeout 10m
  success "kube-fn installed in namespace ${NAMESPACE}"
}

# ── summary ───────────────────────────────────────────────────────────────────
print_summary() {
  local gateway_url="https://${GATEWAY_HOST}"

  echo ""
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo -e "${GREEN}  kube-fn deployed successfully (on-prem)${NC}"
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo ""
  echo "  Namespace:  ${NAMESPACE}"
  echo "  Registry:   ${REGISTRY}"
  echo "  Gateway:    ${gateway_url}"
  echo "  Version:    ${VERSION}"
  echo ""
  echo "  Configure the CLI:"
  echo "    fn config set api-server ${gateway_url}"
  echo ""
  echo "  Deploy a sample function:"
  echo "    cd examples/hello-python"
  echo "    fn deploy"
  echo ""
  echo "  Watch operator logs:"
  echo "    kubectl -n ${NAMESPACE} logs -l app.kubernetes.io/component=operator -f"
  echo ""
  echo "  Upgrade kube-fn after a code change:"
  echo "    ./hack/onprem-deploy.sh --registry ${REGISTRY} --gateway-host ${GATEWAY_HOST} \\"
  echo "      --version <new-version> --skip-ingress --skip-cert-manager --skip-keda"
  echo ""
}

# ── main ──────────────────────────────────────────────────────────────────────
check_prereqs
install_ingress
install_cert_manager
install_keda
install_keda_http_addon
build_and_push
create_registry_secret
install_kube_fn
print_summary
