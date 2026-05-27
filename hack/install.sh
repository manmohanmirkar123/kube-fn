#!/usr/bin/env bash
# install.sh — download and install the fn CLI binary
# Usage: curl -sSL https://raw.githubusercontent.com/manmohanmirkar123/kube-fn/main/hack/install.sh | sh

set -euo pipefail

REPO="manmohanmirkar123/kube-fn"
BINARY="fn"
INSTALL_DIR="${FN_INSTALL_DIR:-/usr/local/bin}"
VERSION="${FN_VERSION:-latest}"

# ── detect OS / arch ──────────────────────────────────────────────────────────
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64)  ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $ARCH" >&2
    exit 1
    ;;
esac

case "$OS" in
  linux|darwin) ;;
  *)
    echo "Unsupported OS: $OS" >&2
    exit 1
    ;;
esac

# ── resolve latest version ────────────────────────────────────────────────────
if [ "$VERSION" = "latest" ]; then
  VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" \
    | grep '"tag_name":' | sed 's/.*"tag_name": "\(.*\)".*/\1/')"
fi

if [ -z "$VERSION" ]; then
  echo "Could not determine latest version. Set FN_VERSION explicitly." >&2
  exit 1
fi

# ── download ──────────────────────────────────────────────────────────────────
TARBALL="fn_${VERSION#v}_${OS}_${ARCH}.tar.gz"
DOWNLOAD_URL="https://github.com/${REPO}/releases/download/${VERSION}/${TARBALL}"

echo "Installing fn ${VERSION} (${OS}/${ARCH}) → ${INSTALL_DIR}/${BINARY}"

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

curl -fsSL "$DOWNLOAD_URL" -o "${TMP}/${TARBALL}"
tar -xzf "${TMP}/${TARBALL}" -C "$TMP"

# ── install ───────────────────────────────────────────────────────────────────
if [ -w "$INSTALL_DIR" ]; then
  mv "${TMP}/${BINARY}" "${INSTALL_DIR}/${BINARY}"
  chmod +x "${INSTALL_DIR}/${BINARY}"
else
  sudo mv "${TMP}/${BINARY}" "${INSTALL_DIR}/${BINARY}"
  sudo chmod +x "${INSTALL_DIR}/${BINARY}"
fi

# ── verify ────────────────────────────────────────────────────────────────────
if command -v fn >/dev/null 2>&1; then
  INSTALLED="$(fn version --short 2>/dev/null || true)"
  echo "✓ fn ${INSTALLED:-${VERSION}} installed successfully"
  echo ""
  echo "Next steps:"
  echo "  fn config set api-server http://localhost:8080"
  echo "  fn init my-function"
  echo "  fn deploy"
else
  echo "✓ Binary installed to ${INSTALL_DIR}/${BINARY}"
  echo "  Add ${INSTALL_DIR} to your PATH if it is not already included."
fi
