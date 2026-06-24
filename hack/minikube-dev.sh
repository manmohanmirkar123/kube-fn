#!/usr/bin/env bash
# minikube-dev.sh — spin up a full kube-fn development environment using minikube
#
# Prerequisites: minikube, kubectl, helm, docker
# Usage: ./hack/minikube-dev.sh [--reset]
#
# Key differences vs kind (local-dev.sh):
#   - Registry : minikube registry addon (localhost:5000 on each node via redirect DaemonSet)
#   - Images   : loaded via `minikube image load` — no push to local registry needed
#   - Ingress  : minikube ingress addon — no helm install of ingress-nginx
#   - Gateway  : http://fn.<minikube-ip>.nip.io — no /etc/hosts changes required

set -euo pipefail

PROFILE="${MINIKUBE_PROFILE:-kube-fn-dev}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
NAMESPACE="fn-system"
MINIKUBE_CPUS="${MINIKUBE_CPUS:-4}"
MINIKUBE_MEMORY="${MINIKUBE_MEMORY:-3g}"
MINIKUBE_DRIVER="${MINIKUBE_DRIVER:-docker}"

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'; NC='\033[0m'
info()    { echo -e "${CYAN}[info]${NC}  $*"; }
success() { echo -e "${GREEN}[ok]${NC}    $*"; }
warn()    { echo -e "${YELLOW}[warn]${NC}  $*"; }
die()     { echo -e "${RED}[error]${NC} $*" >&2; exit 1; }

check_prereqs() {
  for cmd in minikube kubectl helm docker; do
    command -v "$cmd" >/dev/null 2>&1 || die "Required tool not found: $cmd"
  done
}

create_cluster() {
  local host_status
  host_status="$(minikube status -p "$PROFILE" --format '{{.Host}}' 2>/dev/null || true)"

  if [[ "$host_status" == "Running" ]]; then
    if [[ "${1:-}" == "--reset" ]]; then
      info "Deleting existing minikube profile ${PROFILE}"
      minikube delete -p "$PROFILE"
    else
      info "Minikube profile ${PROFILE} already running — skipping creation"
      return
    fi
  elif minikube profile list -o json 2>/dev/null | grep -q "\"${PROFILE}\""; then
    if [[ "${1:-}" == "--reset" ]]; then
      info "Deleting existing minikube profile ${PROFILE}"
      minikube delete -p "$PROFILE"
    else
      info "Restarting stopped minikube profile ${PROFILE}"
      minikube start -p "$PROFILE"
      return
    fi
  fi

  info "Creating minikube cluster: ${PROFILE}"
  info "  driver=${MINIKUBE_DRIVER}  cpus=${MINIKUBE_CPUS}  memory=${MINIKUBE_MEMORY}"
  minikube start \
    -p "$PROFILE" \
    --driver="$MINIKUBE_DRIVER" \
    --cpus="$MINIKUBE_CPUS" \
    --memory="$MINIKUBE_MEMORY" \
    --kubernetes-version=stable \
    --embed-certs
  success "Cluster ready"
}

enable_addons() {
  info "Enabling minikube addons: ingress, registry"
  minikube addons enable ingress -p "$PROFILE"

  # With the Docker driver, `minikube addons enable registry` hangs on
  # "Verifying registry addon" because it tries to reach the registry on
  # a host port that isn't routable at that moment. Run it in the
  # background and rely on `kubectl rollout status` for the real readiness check.
  minikube addons enable registry -p "$PROFILE" &
  local registry_pid=$!

  info "Waiting for ingress-nginx controller"
  kubectl -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=120s

  info "Waiting for in-cluster registry"
  kubectl -n kube-system rollout status deployment/registry --timeout=120s

  kill "$registry_pid" 2>/dev/null || true
  wait "$registry_pid" 2>/dev/null || true
  success "Addons ready"
}

install_cert_manager() {
  info "Installing cert-manager"
  helm upgrade --install cert-manager cert-manager \
    --repo https://charts.jetstack.io \
    --namespace cert-manager --create-namespace \
    --set installCRDs=true \
    --wait --timeout 120s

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
  info "Building operator image"
  docker build -t kube-fn/operator:dev -f "${REPO_ROOT}/controller/Dockerfile" "${REPO_ROOT}"

  info "Building gateway image"
  docker build -t kube-fn/gateway:dev -f "${REPO_ROOT}/gateway/Dockerfile" "${REPO_ROOT}"

  info "Loading images into minikube (this may take a moment)"
  minikube image load kube-fn/operator:dev -p "$PROFILE"
  minikube image load kube-fn/gateway:dev -p "$PROFILE"
  success "Images loaded"
}

install_kube_fn() {
  local minikube_ip
  minikube_ip="$(minikube ip -p "$PROFILE")"

  # minikube registry addon: a redirect DaemonSet forwards localhost:5000 on each
  # node to the in-cluster registry service, so builder Jobs can push/pull without
  # knowing the cluster-internal service name.
  local registry_url="localhost:5000"
  local gateway_host="fn.${minikube_ip}.nip.io"

  info "Installing kube-fn (Helm chart)"
  helm repo add jetstack  https://charts.jetstack.io         2>/dev/null || true
  helm repo add kedacore  https://kedacore.github.io/charts  2>/dev/null || true
  helm repo update
  helm dependency build "${REPO_ROOT}/helm/kube-fn"

  helm upgrade --install kube-fn "${REPO_ROOT}/helm/kube-fn" \
    --namespace "$NAMESPACE" --create-namespace \
    --set installCRDs=true \
    --set "operator.image.repository=kube-fn/operator" \
    --set "operator.image.tag=dev" \
    --set "operator.image.pullPolicy=Never" \
    --set "gateway.image.repository=kube-fn/gateway" \
    --set "gateway.image.tag=dev" \
    --set "gateway.image.pullPolicy=Never" \
    --set "builder.registry.url=${registry_url}" \
    --set httpAddOn.enabled=true \
    --set gateway.ingress.enabled=true \
    --set "gateway.ingress.hosts[0].host=${gateway_host}" \
    --set "gateway.ingress.hosts[0].paths[0].path=/" \
    --set "gateway.ingress.hosts[0].paths[0].pathType=Prefix" \
    --set "global.clusterDomain=${minikube_ip}.nip.io" \
    --wait --timeout 10m
  success "kube-fn installed in namespace ${NAMESPACE}"
}

print_summary() {
  local minikube_ip
  minikube_ip="$(minikube ip -p "$PROFILE")"
  local gateway_url="http://fn.${minikube_ip}.nip.io"

  echo ""
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo -e "${GREEN}  kube-fn local dev environment is ready! (minikube)${NC}"
  echo -e "${GREEN}━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━${NC}"
  echo ""
  echo "  Profile:   ${PROFILE}"
  echo "  Node IP:   ${minikube_ip}"
  echo "  Registry:  localhost:5000  (minikube registry addon)"
  echo "  Gateway:   ${gateway_url}"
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
  echo "  Reload images after a code change:"
  echo "    make minikube-load"
  echo ""
  echo "  Stop / delete the cluster:"
  echo "    minikube stop   -p ${PROFILE}"
  echo "    minikube delete -p ${PROFILE}"
  echo ""
}

# ── main ──────────────────────────────────────────────────────────────────────
check_prereqs
create_cluster "${1:-}"
enable_addons
install_cert_manager
install_keda
install_keda_http_addon
build_and_load_images
install_kube_fn
print_summary
