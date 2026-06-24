#!/usr/bin/env bash
# cleanup.sh — tear down the kube-fn demo environment
#
# Usage:
#   ./hack/cleanup.sh              # delete functions + kube-fn, keep cluster
#   ./hack/cleanup.sh --all        # delete everything including the kind cluster and registry

set -euo pipefail

CLUSTER_NAME="kube-fn-dev"
REGISTRY_NAME="kind-registry"
NAMESPACE="fn-system"
ALL=false

for arg in "$@"; do
  case "$arg" in
    --all) ALL=true ;;
  esac
done

RED='\033[0;31m'; GREEN='\033[0;32m'; CYAN='\033[0;36m'; NC='\033[0m'
info()    { echo -e "${CYAN}[info]${NC}  $*"; }
success() { echo -e "${GREEN}[ok]${NC}    $*"; }
warn()    { echo -e "${RED}[warn]${NC}  $*"; }

if [ "$ALL" = true ]; then
  # When deleting the full cluster, skip all kubectl/helm calls —
  # kind delete cluster removes everything instantly without webhook timeouts.
  info "Full teardown requested — skipping per-resource cleanup (kind handles it)"
else

# ── 1. Strip finalizers and delete all deployed functions ─────────────────────
info "Deleting all functions..."
for resource in functions triggers revisions functionbuilds; do
  kubectl get "$resource" --all-namespaces --ignore-not-found -o json 2>/dev/null \
    | python3 -c "
import json, sys
items = json.load(sys.stdin).get('items', [])
for i in items:
    ns = i['metadata'].get('namespace','default')
    name = i['metadata']['name']
    print(f'{ns}/{name}')
" 2>/dev/null | while IFS=/ read -r ns name; do
    kubectl patch "$resource" "$name" -n "$ns" \
      -p '{"metadata":{"finalizers":[]}}' --type=merge 2>/dev/null || true
  done
  kubectl delete "$resource" --all --all-namespaces --ignore-not-found --timeout=30s 2>/dev/null || true
done
success "Functions removed"

# ── 2. Uninstall kube-fn ─────────────────────────────────────────────────────
info "Uninstalling kube-fn..."
helm uninstall kube-fn --namespace "$NAMESPACE" --ignore-not-found 2>/dev/null || true
# Helm keeps CRDs due to resource policy — delete them explicitly
kubectl delete crd \
  functions.fn.kube-fn.io \
  revisions.fn.kube-fn.io \
  triggers.fn.kube-fn.io \
  functionbuilds.fn.kube-fn.io \
  --ignore-not-found 2>/dev/null || true
kubectl delete namespace "$NAMESPACE" --ignore-not-found --wait=false 2>/dev/null || true
success "kube-fn uninstalled"

fi  # end of kubectl-based cleanup block

if [ "$ALL" = false ]; then
  echo ""
  echo "Done. Cluster '${CLUSTER_NAME}' is still running."
  echo "Run with --all to also delete the cluster and local registry."
  exit 0
fi

# ── 3. Delete kind cluster (removes everything instantly, no webhook timeouts) ─
if kind get clusters 2>/dev/null | grep -q "^${CLUSTER_NAME}$"; then
  info "Deleting kind cluster '${CLUSTER_NAME}'..."
  kind delete cluster --name "$CLUSTER_NAME"
  success "Cluster deleted"
else
  warn "Cluster '${CLUSTER_NAME}' not found — skipping"
fi

# ── 4. Remove local registry container ───────────────────────────────────────
if docker inspect "$REGISTRY_NAME" >/dev/null 2>&1; then
  info "Removing local registry container '${REGISTRY_NAME}'..."
  docker stop "$REGISTRY_NAME" && docker rm "$REGISTRY_NAME"
  success "Registry removed"
else
  warn "Registry container '${REGISTRY_NAME}' not found — skipping"
fi

echo ""
success "Demo environment fully cleaned up."
