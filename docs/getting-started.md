# Getting Started with kube-fn

This guide walks you from zero to a deployed function in under 10 minutes using a local kind cluster.

## Prerequisites

| Tool | Min version | Install |
|------|-------------|---------|
| Docker | 24.x | [docs.docker.com](https://docs.docker.com/get-docker/) |
| kind | 0.22 | `brew install kind` |
| kubectl | 1.29 | `brew install kubectl` |
| Helm | 3.14 | `brew install helm` |
| Go | 1.22 | `brew install go` *(for Go functions only)* |

## 1. Install the fn CLI

```bash
curl -sSL https://raw.githubusercontent.com/kube-fn/kube-fn/main/hack/install.sh | sh
fn version
```

Or via Go:

```bash
go install github.com/manmohanmirkar123/kube-fn/cmd/fn@latest
```

## 2. Spin up a local cluster

```bash
git clone https://github.com/manmohanmirkar123/kube-fn.git
cd kube-fn
./hack/local-dev.sh
```

This script:
- Creates a 3-node kind cluster (`kube-fn-dev`)
- Starts a local container registry on `localhost:5001`
- Installs ingress-nginx, cert-manager, KEDA
- Installs kube-fn via Helm into the `fn-system` namespace

The script is idempotent — run it again to pick up chart updates. Pass `--reset` to tear down and recreate the cluster.

## 3. Configure the CLI

```bash
fn config set api-server http://localhost:80
fn config set namespace default
```

Verify connectivity:

```bash
fn status  # should show an empty function list
```

## 4. Deploy your first function

### Python (HTTP)

```bash
mkdir my-api && cd my-api

cat > app.py << 'EOF'
def handler(event, context):
    name = event.get("query", {}).get("name", "World")
    return {
        "statusCode": 200,
        "body": f"Hello, {name}! from kube-fn",
    }
EOF

echo "# no extra dependencies" > requirements.txt

fn init        # interactive wizard, accept defaults
fn deploy
```

Watch the build logs stream in your terminal. When the deploy completes:

```bash
fn status my-api
# NAME     RUNTIME      STATUS  REPLICAS  URL
# my-api   python3.11   Ready   1         http://my-api.default.fn.localhost
```

Test it:

```bash
curl http://my-api.default.fn.localhost/?name=kube-fn
# Hello, kube-fn! from kube-fn
```

### Go (HTTP)

```bash
mkdir my-go-api && cd my-go-api

cat > main.go << 'EOF'
package main

import (
    "context"
    "fmt"
)

type Event struct {
    Path    string            `json:"path"`
    Method  string            `json:"method"`
    Query   map[string]string `json:"query"`
    Headers map[string]string `json:"headers"`
}

type Response struct {
    StatusCode int    `json:"statusCode"`
    Body       string `json:"body"`
}

func Handler(ctx context.Context, e Event) (*Response, error) {
    name := e.Query["name"]
    if name == "" {
        name = "World"
    }
    return &Response{
        StatusCode: 200,
        Body:       fmt.Sprintf("Hello, %s! from kube-fn (Go)", name),
    }, nil
}

func main() {}
EOF

go mod init my-go-api
fn init --runtime go1.22 --handler main.Handler
fn deploy
```

## 5. Scale-to-zero and back

kube-fn functions default to `minReplicas: 0`. After the cooldown period (60 s by default), the function scales to zero.

```bash
fn status my-api
# REPLICAS: 0

# First request after scale-to-zero incurs a cold start (~1-3 s for Python)
curl http://my-api.default.fn.localhost/
```

To prevent cold starts for latency-sensitive functions:

```yaml
# fn.yaml
scaling:
  minReplicas: 1
  maxReplicas: 20
```

```bash
fn deploy  # re-deploy with new scaling config
```

## 6. Environment variables and secrets

```bash
# Add env vars
fn config env set MY_VAR=hello --function my-api
fn deploy

# Inject a Kubernetes Secret
kubectl create secret generic my-secrets --from-literal=API_KEY=supersecret

# Reference in fn.yaml:
# secrets:
#   - name: my-secrets
#     env: API_KEY
fn deploy
```

## 7. Logs and events

```bash
# Tail live logs
fn logs my-api -f

# Last 100 lines
fn logs my-api --tail 100

# Kubernetes events for the function
fn events my-api
```

## 8. Canary deployment

```bash
# Deploy a new version
fn deploy --tag v2

# Shift 20% of traffic to v2
fn rollout my-api --canary 20

# Promote to 100%
fn rollout my-api --promote

# Or roll back
fn rollback my-api
```

## 9. Event-driven functions (Kafka)

See [examples/event-handler/](../examples/event-handler/) for a complete Kafka event handler example.

```bash
cd examples/event-handler
fn deploy

# Watch it process events
fn logs event-handler -f
```

## 10. Scheduled functions (Cron)

See [examples/cron-job/](../examples/cron-job/) for a cron-triggered cleanup function.

```bash
cd examples/cron-job
fn deploy

fn status cron-cleanup
# Next run: 2024-01-15 02:00:00 UTC
```

## Uninstall

```bash
fn delete my-api
./hack/local-dev.sh --reset  # or: kind delete cluster --name kube-fn-dev
```

## Next steps

- [Architecture](./architecture.md) — how kube-fn works internally
- [API Reference](./api-reference.md) — REST API for the gateway
- [fn.yaml Reference](./api-reference.md#fnyaml) — all fn.yaml fields
