# kube-fn

**Production-grade Kubernetes Serverless Platform**  
Heroku + AWS Lambda + GitOps — for any Kubernetes cluster.

```
fn deploy app.py
# ✓ Source packaged (3.2 KB)
# ✓ Build started  [====================] 42s
# ✓ Image pushed   registry/my-api@sha256:abc123
# ✓ Deployed       my-api → https://my-api.default.fn.example.com
# ✓ Ready          1/1 replicas, scaled-to-zero enabled
```

---

## Why kube-fn?

| | AWS Lambda | Knative | OpenFaaS | **kube-fn** |
|--|--|--|--|--|
| Scale to zero | ✓ | ✓ | paid | ✓ |
| On-prem / air-gapped | ✗ | ✓ | ✓ | ✓ |
| Multi-runtime | ✓ | partial | partial | ✓ (8 runtimes) |
| GitOps native | ✗ | ✗ | ✗ | ✓ |
| Canary / traffic split | ✓ | ✓ | ✗ | ✓ |
| Kafka / NATS triggers | ✓ | partial | partial | ✓ |
| Built-in observability | ✓ | ✗ | ✗ | ✓ |
| `fn deploy` DX | ✓ | ✗ | partial | ✓ |
| Vendor lock-in | AWS | none | none | none |

---

## Features

- **One-command deploy** — `fn deploy` builds, pushes, and deploys from source
- **Scale to zero** — KEDA-powered, cold starts under 2 s for Python/Node
- **8 runtimes** — Python 3.11/3.12, Node.js 18/20, Go 1.21/1.22, Java 17/21, Ruby 3.2, Rust 1.85
- **Event-driven** — Kafka, NATS, cron, webhook, and HTTP triggers
- **Canary deployments** — traffic split with `fn rollout --canary 20`
- **Instant rollback** — `fn rollback` switches traffic in under 1 s
- **Revision history** — every deploy creates an immutable snapshot
- **GitOps ready** — ArgoCD / Flux compatible via CRD-native API
- **Secrets injection** — Kubernetes Secrets mounted as env vars
- **Observability built-in** — Prometheus metrics, OpenTelemetry traces, structured logs
- **Production hardened** — mTLS, RBAC, NetworkPolicies, Pod Security Standards
- **Air-gap support** — works with private registries and disconnected clusters

---

## Quick Start

### Install the CLI

```bash
curl -sSL https://raw.githubusercontent.com/manmohanmirkar123/kube-fn/main/hack/install.sh | sh
```


### Local dev cluster (kind)

```bash
git clone https://github.com/manmohanmirkar123/kube-fn.git
cd kube-fn
./hack/local-dev.sh   # sets up kind + ingress + cert-manager + KEDA + kube-fn
```

Once the cluster is up, port-forward the gateway in a dedicated terminal and keep it running:

```bash
kubectl port-forward -n fn-system svc/kube-fn-gateway 8080:80
```

Then point the CLI at it (one-time):

```bash
fn config set api-server http://localhost:8080
```

### Deploy a function

```bash
mkdir hello && cd hello
echo 'def handler(e, ctx): return {"statusCode": 200, "body": "Hello!"}' > app.py
fn init
fn deploy

curl http://localhost:8080/hello
# Hello!
```

See [docs/getting-started.md](docs/getting-started.md) for the full walkthrough.

---

## Install (production)

### Helm

```bash
helm upgrade --install kube-fn \
  oci://ghcr.io/kube-fn/charts/kube-fn \
  --version 0.1.0 \
  --namespace fn-system --create-namespace \
  --set installCRDs=true \
  --set global.clusterDomain=fn.example.com \
  --set builder.registry=registry.example.com/functions \
  --set gateway.ingress.enabled=true \
  --set "gateway.ingress.hosts[0].host=api.fn.example.com" \
  --wait
```

### Prerequisites

- Kubernetes 1.28+
- cert-manager (TLS) — `helm install cert-manager jetstack/cert-manager`
- KEDA (scale-to-zero) — `helm install keda kedacore/keda`
- ingress-nginx (ingress) — `helm install ingress-nginx ingress-nginx/ingress-nginx`
- A container registry accessible from the cluster

---

## CLI Reference

```
fn init        [flags]              Initialize fn.yaml in current directory
fn deploy      [flags]              Build and deploy the current directory
fn status      [name]               Show function status (all or specific)
fn logs        <name> [flags]       Stream function logs
fn events      <name>               Show Kubernetes events for a function
fn scale       <name> --replicas N  Scale a function to N replicas
fn rollout     <name> [flags]       Manage canary traffic splits
fn rollback    <name> [--revision]  Roll back to previous (or named) revision
fn delete      <name>               Delete a function and all its resources
fn config      <subcommand>         Manage CLI configuration
fn version                          Print version information

Global flags:
  -n, --namespace string    Kubernetes namespace (default: default)
  -o, --output string       Output format: table | json | yaml (default: table)
  -v, --verbose             Enable verbose logging
      --api-url string      Override gateway URL
      --context string      Kubernetes context to use
```

---

## Architecture

```
Developer → fn CLI → API Gateway → kube-fn Operator (controller-runtime)
                                         │
                          ┌──────────────┼──────────────┐
                          ▼              ▼              ▼
                     Function CRD   Revision CRD   Trigger CRD
                          │              │
                          │         Deployment + Service + HPA/KEDA
                          │
                     Build Job (Kaniko / Buildpacks)
                          │
                     Container Registry
```

See [docs/architecture.md](docs/architecture.md) for the detailed design.

---

## Supported Runtimes

| Runtime | Handler field | Entry point | Base image |
|---------|---------------|-------------|------------|
| `python3.11` | `module.function` | ASGI shim calls `module.function(event, ctx)` | python:3.11-slim |
| `python3.12` | `module.function` | ASGI shim calls `module.function(event, ctx)` | python:3.12-slim |
| `nodejs18` | _(unused)_ | `node index.js` — server must listen on `$PORT` | node:18-alpine |
| `nodejs20` | _(unused)_ | `node index.js` — server must listen on `$PORT` | node:20-alpine |
| `go1.21` | _(unused)_ | `go build -o /fn .` — binary must listen on `$PORT` | distroless/static:nonroot |
| `go1.22` | _(unused)_ | `go build -o /fn .` — binary must listen on `$PORT` | distroless/static:nonroot |
| `java17` | `com.example.Handler` | `java -jar app.jar` — JAR must listen on `$PORT` | eclipse-temurin:17-jre-alpine |
| `java21` | `com.example.Handler` | `java -jar app.jar` — JAR must listen on `$PORT` | eclipse-temurin:21-jre-alpine |
| `ruby3.2` | _(unused)_ | `bundle exec puma -b tcp://0.0.0.0:$PORT` | ruby:3.2-slim |
| `rust1.85` | `<binary-name>` | `cargo build --release` — binary must listen on `$PORT` | distroless/static:nonroot |

---

## Examples

| Example | Runtime | Trigger |
|---------|---------|---------|
| [hello-python](examples/hello-python/) | Python 3.11 | HTTP |
| [hello-nodejs](examples/hello-nodejs/) | Node.js 20 | HTTP |
| [hello-go](examples/hello-go/) | Go 1.22 | HTTP |
| [hello-java](examples/hello-java/) | Java 21 | HTTP |
| [hello-ruby](examples/hello-ruby/) | Ruby 3.2 | HTTP |
| [hello-rust](examples/hello-rust/) | Rust | HTTP |
| [event-handler](examples/event-handler/) | Go 1.22 | Kafka |
| [cron-job](examples/cron-job/) | Python 3.11 | Cron |

### Python

```bash
mkdir hello-python && cd hello-python
```

```python
# app.py
def handler(event, ctx):
    return {"statusCode": 200, "body": "Hello from Python!"}
```

```yaml
# fn.yaml
name: hello-python
runtime: python3.11
handler: app.handler   # <module>.<function>
```

```bash
fn deploy
curl http://localhost:8080/hello-python
```

### Node.js

Write a plain HTTP server that listens on `process.env.PORT`. No framework required.

```bash
mkdir hello-nodejs && cd hello-nodejs
```

```js
// index.js
const http = require('http');
http.createServer((req, res) => {
  if (req.url === '/healthz') {
    res.writeHead(200); res.end('{"status":"ok"}'); return;
  }
  res.writeHead(200, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify({ message: 'Hello from Node.js!' }));
}).listen(process.env.PORT || 8080);
```

```json
// package.json  (required even with no dependencies)
{ "name": "hello-nodejs", "version": "1.0.0", "main": "index.js" }
```

```yaml
# fn.yaml
name: hello-nodejs
runtime: nodejs20
handler: index.handler   # value is stored but not used by the runtime
```

```bash
fn deploy
curl http://localhost:8080/hello-nodejs
```

> **Note:** `package-lock.json` is optional. If present, `npm ci` is used; otherwise `npm install`.

### Go

Write a standard `net/http` server. The builder compiles with `go build -o /fn .`.

```bash
mkdir hello-go && cd hello-go
go mod init hello-go
# Pin to go 1.22 to match the builder image
sed -i '' 's/^go .*/go 1.22.0/' go.mod
touch go.sum   # required; stays empty when there are no external dependencies
```

```go
// main.go
package main

import (
    "encoding/json"
    "net/http"
    "os"
)

func main() {
    http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("Content-Type", "application/json")
        json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
    })
    http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("Content-Type", "application/json")
        json.NewEncoder(w).Encode(map[string]any{
            "message": "Hello from Go!",
            "method":  r.Method,
        })
    })
    port := os.Getenv("PORT")
    if port == "" { port = "8080" }
    http.ListenAndServe(":"+port, nil)
}
```

```yaml
# fn.yaml
name: hello-go
runtime: go1.22
handler: main
```

```bash
fn deploy
curl http://localhost:8080/hello-go
```

> **Notes:**
> - `go.mod` must specify `go 1.22.x` or earlier. The builder image is `golang:1.22-alpine`.
> - `go.sum` must exist (create empty with `touch go.sum` for stdlib-only modules).
> - Do not leave a compiled binary in the source directory — it will exceed the 3 MB upload limit.

### Java

Uses Maven. Source must follow the standard Maven layout.

```bash
mkdir -p hello-java/src/main/java/io/kubefn && cd hello-java
```

```
hello-java/
  fn.yaml
  pom.xml
  src/main/java/io/kubefn/Handler.java
```

```java
// src/main/java/io/kubefn/Handler.java
package io.kubefn;

import com.sun.net.httpserver.*;   // built into the JDK — no Maven dependency needed
import java.net.InetSocketAddress;

public class Handler {
    public static void main(String[] args) throws Exception {
        int port = Integer.parseInt(System.getenv().getOrDefault("PORT", "8080"));
        HttpServer server = HttpServer.create(new InetSocketAddress(port), 0);
        server.createContext("/healthz", ex -> {
            byte[] body = "{\"status\":\"ok\"}".getBytes();
            ex.getResponseHeaders().set("Content-Type", "application/json");
            ex.sendResponseHeaders(200, body.length);
            ex.getResponseBody().write(body); ex.close();
        });
        server.createContext("/", ex -> {
            byte[] body = "{\"message\":\"Hello from Java!\"}".getBytes();
            ex.getResponseHeaders().set("Content-Type", "application/json");
            ex.sendResponseHeaders(200, body.length);
            ex.getResponseBody().write(body); ex.close();
        });
        server.start();
    }
}
```

```xml
<?xml version="1.0" encoding="UTF-8"?>
<project xmlns="http://maven.apache.org/POM/4.0.0"
         xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"
         xsi:schemaLocation="http://maven.apache.org/POM/4.0.0 http://maven.apache.org/xsd/maven-4.0.0.xsd">
  <modelVersion>4.0.0</modelVersion>
  <groupId>io.kubefn</groupId>
  <artifactId>hello-java</artifactId>
  <version>1.0.0</version>
  <packaging>jar</packaging>
  <properties>
    <maven.compiler.source>21</maven.compiler.source>
    <maven.compiler.target>21</maven.compiler.target>
  </properties>
  <build>
    <plugins>
      <plugin>
        <groupId>org.apache.maven.plugins</groupId>
        <artifactId>maven-jar-plugin</artifactId>
        <version>3.3.0</version>
        <configuration>
          <archive>
            <manifest>
              <mainClass>io.kubefn.Handler</mainClass>
            </manifest>
          </archive>
        </configuration>
      </plugin>
    </plugins>
  </build>
</project>
```

```yaml
# fn.yaml
name: hello-java
runtime: java21
handler: io.kubefn.Handler
memory: 512Mi   # Java needs more memory
timeout: 60     # allow for JVM cold start (~15-30s)
```

```bash
fn deploy
curl http://localhost:8080/hello-java
```

> **Notes:**
> - Source must be in `src/main/java/` — Maven's standard layout. Place `Handler.java` at `src/main/java/io/kubefn/Handler.java`, not the project root.
> - `com.sun.net.httpserver` is part of the JDK. Do **not** add it as a Maven dependency.
> - First request after cold start may be slow due to JVM startup (~15-30 s).

### Ruby

Uses Puma as the HTTP server. Run `bundle install` locally to generate `Gemfile.lock` before deploying.

```bash
mkdir hello-ruby && cd hello-ruby
```

```ruby
# config.ru
require 'json'
run lambda { |env|
  return [200, { 'Content-Type' => 'application/json' }, ['{"status":"ok"}']] if env['PATH_INFO'] == '/healthz'
  [200, { 'Content-Type' => 'application/json' },
   [JSON.generate({ message: 'Hello from Ruby!', method: env['REQUEST_METHOD'] })]]
}
```

```ruby
# Gemfile
source 'https://rubygems.org'
gem 'puma', '~> 6.0'
gem 'rack', '~> 3.0'
```

```yaml
# fn.yaml
name: hello-ruby
runtime: ruby3.2
handler: app
```

```bash
bundle install   # generates Gemfile.lock — required before deploy
fn deploy
curl http://localhost:8080/hello-ruby
```

> **Note:** `Gemfile.lock` must be present. The builder runs `bundle install` from the lock file.

### Rust

Uses Cargo. The binary name in `handler` must match `[package] name` in `Cargo.toml`. No external dependencies needed — the HTTP server uses stdlib only.

```bash
mkdir hello-rust && cd hello-rust
source "$HOME/.cargo/env"   # if cargo not yet in PATH after fresh install
cargo init --name hello-rust
echo 'target/' > .fnignore
```

```toml
# Cargo.toml — no [dependencies] needed, stdlib HTTP server
[package]
name = "hello-rust"
version = "0.1.0"
edition = "2021"
```

```rust
// src/main.rs
use std::io::{BufRead, BufReader, Write};
use std::net::TcpListener;

fn main() {
    let port = std::env::var("PORT").unwrap_or_else(|_| "8080".to_string());
    let addr = format!("0.0.0.0:{port}");
    let listener = TcpListener::bind(&addr).expect("bind failed");
    println!("Listening on :{port}");

    for stream in listener.incoming() {
        let Ok(mut stream) = stream else { continue };
        let mut reader = BufReader::new(stream.try_clone().unwrap());

        let mut line = String::new();
        loop {
            line.clear();
            reader.read_line(&mut line).unwrap_or(0);
            if line == "\r\n" || line.is_empty() { break; }
        }

        let body = r#"{"message":"Hello from kube-fn Rust!"}"#;
        let response = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(), body
        );
        let _ = stream.write_all(response.as_bytes());
    }
}
```

```yaml
# fn.yaml
name: hello-rust
runtime: rust1.85
handler: hello-rust   # must match Cargo.toml [package] name
memory: 64Mi
```

```bash
cargo fetch          # generates Cargo.lock without compiling
fn deploy
curl http://localhost:8080/hello-rust
```

> **Notes:**
> - `Cargo.lock` must be present before `fn deploy` — `cargo fetch` generates it without a full compile.
> - Add `target/` to `.fnignore` to exclude compiled artifacts from the upload tarball.
> - First build takes 3–5 minutes (full Rust compile inside the cluster).
> - Use `runtime: rust1.85` — earlier versions do not support Cargo.lock v4 generated by Rust 1.85+.

```
# .fnignore
target/
```

---

## Demo Cleanup

### Remove functions and kube-fn (keep the cluster)

```bash
./hack/cleanup.sh
```

This deletes all deployed functions, triggers, and revisions, then uninstalls the kube-fn Helm release and removes the `fn-system` namespace. The kind cluster keeps running so you can reinstall fresh with `./hack/local-dev.sh`.

### Tear down everything

```bash
./hack/cleanup.sh --all
```

Additionally removes KEDA, cert-manager, ingress-nginx, the kind cluster (`kube-fn-dev`), and the local registry container (`kind-registry`).

### Manual steps (if needed)

```bash
# Delete a specific function
fn delete <function-name>

# Delete all functions in a namespace
kubectl delete functions --all -n default

# Uninstall kube-fn only
helm uninstall kube-fn -n fn-system
kubectl delete namespace fn-system

# Delete the kind cluster
kind delete cluster --name kube-fn-dev

# Remove the local registry container
docker stop kind-registry && docker rm kind-registry
```

---

## Contributing

```bash
git clone https://github.com/manmohanmirkar123/kube-fn.git
cd kube-fn

make build      # build all binaries
make test       # run unit tests
make lint       # golangci-lint

./hack/local-dev.sh     # local kind cluster
make kind-load          # load dev images into cluster
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

---

## License

Apache 2.0 — see [LICENSE](LICENSE).
