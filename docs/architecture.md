# kube-fn Architecture

## Overview

kube-fn is a Kubernetes-native serverless platform. It provides an AWS Lambda-like developer experience (write a function, run `fn deploy`) on top of any Kubernetes cluster — on-prem, edge, hybrid-cloud, or air-gapped.

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                            Developer Workflow                               │
│                                                                             │
│   fn init  ──►  fn deploy  ──►  fn status  ──►  fn logs  ──►  fn rollback  │
└─────────────────────────────────┬───────────────────────────────────────────┘
                                  │ HTTPS / REST
                                  ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                            API Gateway                                      │
│  ┌──────────────┐  ┌──────────────┐  ┌──────────────┐  ┌────────────────┐  │
│  │  Auth (JWT/  │  │  Rate Limit  │  │   Function   │  │  Reverse Proxy │  │
│  │  API Key)    │  │  (per-fn)    │  │  CRUD API    │  │  (live traffic)│  │
│  └──────────────┘  └──────────────┘  └──────────────┘  └────────────────┘  │
└─────────────────────────────────┬───────────────────────────────────────────┘
                                  │ controller-runtime client
                                  ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│                        Kubernetes Control Plane                             │
│                                                                             │
│  ┌────────────────────────────────────────────────────────────────────────┐ │
│  │                        kube-fn Operator                                │ │
│  │  ┌──────────────────┐  ┌──────────────────┐  ┌──────────────────────┐ │ │
│  │  │ FunctionReconciler│  │RevisionReconciler│  │ TriggerReconciler    │ │ │
│  │  └────────┬─────────┘  └────────┬─────────┘  └──────────┬───────────┘ │ │
│  └───────────┼───────────────────────────────────────────────┼────────────┘ │
│              │ creates/updates                               │ creates       │
│              ▼                                               ▼               │
│  ┌───────────────────┐                         ┌─────────────────────────┐  │
│  │  Function CRD     │──── new spec hash ────► │  Revision CRD (immut.)  │  │
│  │  (fn.kube-fn.io)  │                         │  + Deployment           │  │
│  └───────────────────┘                         │  + Service              │  │
│  ┌───────────────────┐                         │  + HPA / KEDA           │  │
│  │  Trigger CRD      │                         └─────────────────────────┘  │
│  │  (HTTP/Kafka/Cron)│                                                      │
│  └───────────────────┘                                                      │
└─────────────────────────────────────────────────────────────────────────────┘
                                  │
              ┌───────────────────┼──────────────────────┐
              │                   │                      │
              ▼                   ▼                      ▼
  ┌─────────────────┐  ┌──────────────────┐  ┌────────────────────┐
  │  Build Pipeline │  │  Autoscaler      │  │  Observability     │
  │                 │  │                  │  │                    │
  │  Buildpacks /   │  │  KEDA            │  │  Prometheus        │
  │  Kaniko Job     │  │  minReplicas: 0  │  │  Grafana           │
  │  Registry push  │  │  lagThreshold    │  │  OTel Collector    │
  └─────────────────┘  └──────────────────┘  │  Tempo / Loki      │
                                              └────────────────────┘
```

---

## Custom Resource Definitions

### Function

The top-level user-facing resource. Spec changes create a new `Revision`.

```
Function
├── spec
│   ├── runtime        (python3.11 | go1.22 | nodejs20 | …)
│   ├── handler        (module.function)
│   ├── image          (pre-built image, optional)
│   ├── env[]          (name/value pairs)
│   ├── scaling        (minReplicas, maxReplicas, provider, cooldownSeconds)
│   ├── triggers[]     (http | kafka | nats | cron | webhook)
│   ├── traffic[]      (revision → weight for canary splits)
│   ├── build          (builder, registryURL, noCache, cacheFrom)
│   └── timeout
└── status
    ├── currentRevision
    ├── previousRevision
    ├── readyReplicas
    ├── url
    └── conditions[]   (Ready, Progressing, Scaled)
```

### Revision

Immutable snapshot of a Function spec + built image. Never mutated after creation.

```
Revision
├── spec  (copy of FunctionSpec at creation time + image digest)
└── status
    ├── phase  (Deploying | Active | Inactive | Failed)
    ├── image
    └── readyReplicas
```

### Trigger

Wires an external event source to a Function.

```
Trigger
├── spec
│   ├── functionRef   (name of the Function)
│   └── trigger
│       ├── type  (http | kafka | nats | cron | webhook)
│       └── <type>  (type-specific config)
└── status
    ├── active
    └── endpoint
```

### FunctionBuild

Tracks a single build job lifecycle.

```
FunctionBuild
├── spec
│   ├── functionRef, namespace, runtime, handler
│   ├── sourceRef   (ConfigMap or inline tar base64)
│   └── push        (registryURL, imageName, tag)
└── status
    ├── phase  (Pending | Building | Pushed | Failed)
    ├── image
    └── startTime / completionTime
```

---

## Operator Architecture

The operator follows the standard controller-runtime pattern with three reconcilers sharing one Manager:

```
Manager (leader-elected, 2 replicas, PDB minAvailable 1)
├── FunctionReconciler
│   ├── watches: Function (owns), Revision, Ingress, Deployment
│   ├── on spec change: hash FunctionSpec → create Revision
│   ├── reconcileIngress: <name>.<ns>.fn.<clusterDomain> + TLS
│   ├── reconcileTraffic: update Service selector per traffic split
│   └── pruneRevisions: keep last N per revisionHistoryLimit
├── RevisionReconciler
│   ├── watches: Revision (owns), Deployment, Service, HPA
│   ├── delegates: DeploymentReconciler, ServiceReconciler, HPAReconciler
│   └── syncStatus: Deployment → RevisionPhase
└── TriggerReconciler
    ├── HTTP/Webhook: patch Ingress path rules
    └── Kafka/NATS/Cron: create/update KEDA ScaledObject
```

**Spec hashing** (sha256 of marshaled FunctionSpec) prevents unnecessary Revision churn — identical reapplications are no-ops.

**Finalizers** on both Function and Revision ensure cascading deletion is orderly:  
`Function deleted` → scale all Revisions to 0 → delete Revisions → remove finalizer → delete Function.

---

## Build Pipeline

```
fn deploy
    │
    ├─ package source → .tar.gz (respects .fnignore)
    ├─ POST /v1/builds/source   (multipart upload)
    │
    └─ API creates FunctionBuild CR
           │
           └─ BuildController watches FunctionBuild
                  │
                  ├─ if builder == "buildpacks"
                  │      LaunchJob: buildpacksio/pack
                  │        init: extract source tar
                  │        main: pack build → push
                  │
                  └─ if builder == "kaniko"
                         LaunchJob: gcr.io/kaniko-project/executor
                           generate Dockerfile (runtimes.go)
                           kaniko --cache=true → push
                  │
                  └─ on job completion: update FunctionBuild.status.image
                         → FunctionController detects new image → new Revision
```

---

## Autoscaling

```
KEDA ScaledObject
├── scaleTargetRef: Revision Deployment
├── minReplicaCount: 0         ← scale-to-zero
├── maxReplicaCount: 100
├── cooldownPeriod: 60s
└── triggers:
    ├── type: kafka
    │   lagThreshold: 100      ← lag / partitions = desired replicas
    ├── type: prometheus
    │   query: fn_requests_in_flight{function="my-fn"}
    └── type: cron
        timezone: UTC
        start: 30 8 * * 1-5   ← scale up before business hours
        end:   0  20 * * 1-5
        desiredReplicas: 5
```

Cold-start mitigation: set `minReplicas: 1` per Function, or use KEDA's cron scaler to pre-warm before expected traffic.

---

## Gateway

```
Client request
    │
    ▼
[TLS termination — ingress-nginx / cert-manager]
    │
    ▼
Gateway :8080
    │
    ├─ /v1/...       Management API
    │      └─ auth middleware → CRUD via controller-runtime client
    │
    └─ /<function>   Live traffic proxy
           │
           └─ auth middleware
                  └─ FunctionProxy
                         └─ httputil.ReverseProxy → Function Service
                                (http://<name>.<ns>.svc.cluster.local:80)
```

The Function Service is a stable ClusterIP that points to the active Revision's pod selector. Traffic splits (canary) are implemented by updating the Service selector at the FunctionController level, routing a percentage of requests to the canary Revision's pods via weighted Endpoints.

---

## Security Model

| Layer | Mechanism |
|-------|-----------|
| Authentication | JWT (JWKS cached 5 min) or API key (sha256 hash lookup) |
| Authorization | Kubernetes RBAC (per-namespace ServiceAccounts) |
| Network | Namespace-scoped NetworkPolicies (Cilium); egress locked down by default |
| Pod security | `runAsNonRoot`, `readOnlyRootFilesystem`, `allowPrivilegeEscalation: false`, `drop: [ALL]` |
| Secrets | Kubernetes Secrets injected as env vars; never stored in Function spec |
| Image signing | Cosign / Sigstore signatures verified at admission (optional) |
| Supply chain | SBOM generated per release by GoReleaser / Syft |
| Multi-tenancy | Namespace isolation; operator enforces RBAC; no cross-namespace function access |

---

## Observability

```
Functions (port 9090 /metrics)
    │  Prometheus scrape (ServiceMonitor)
    ▼
Prometheus ──────────────────────► Grafana dashboards
    │
    └─ AlertManager → PagerDuty / Slack

Functions (OTLP gRPC :4317)
    │
    ▼
OTel Collector
    ├─ traces  → Tempo
    ├─ metrics → Prometheus remote-write
    └─ logs    → Loki

Key metrics:
  fn_requests_total{function,namespace,status}
  fn_request_duration_seconds{function,namespace,quantile}
  fn_cold_starts_total{function,namespace}
  fn_scale_to_zero_events_total{function,namespace}
  fn_build_duration_seconds{function,namespace,builder}
  fn_gateway_requests_total{path,method,status}
```

---

## Data Flow: `fn deploy app.py`

```
1. fn deploy
   a. Read fn.yaml → FunctionConfig
   b. Detect runtime if not set (requirements.txt → python3.11)
   c. tar.gz source directory (respect .fnignore) → temp file
   d. POST /v1/namespaces/<ns>/builds/source (multipart)

2. API Gateway
   a. Authenticate request
   b. Create FunctionBuild CR in Kubernetes
   c. Return build ID to CLI

3. CLI streams build logs
   a. GET /v1/builds/<id>/logs (SSE stream)
   b. Display progress spinner + log lines

4. Build Job (Kaniko or Buildpacks)
   a. Extract source tar
   b. Generate Dockerfile (if Kaniko + auto runtime)
   c. Build image
   d. Push to registry (localhost:5001 in dev, ECR/GCR in prod)
   e. Update FunctionBuild.status.image + phase=Pushed

5. FunctionController (operator)
   a. Detects new image in FunctionBuild
   b. Hashes new FunctionSpec
   c. Creates Revision CR (immutable, revisionNumber++)
   d. Revision gets Deployment + Service + HPA/KEDA ScaledObject
   e. Updates Function.status.currentRevision
   f. Updates Ingress to route traffic

6. CLI polls fn status
   a. GET /v1/namespaces/<ns>/functions/<name>
   b. Waits until status.conditions[Ready] = True
   c. Prints URL + replica count

Total time (cached layer): ~15 seconds
Total time (cold build):   ~90 seconds
```

---

## High Availability

```
Control plane:
  Operator:  2 replicas, PDB minAvailable 1, leader election
  Gateway:   3 replicas, PDB minAvailable 2, HPA 3-20 replicas

Function workloads:
  TopologySpreadConstraints: maxSkew 1 across nodes
  PodAntiAffinity: preferred spread across zones
  Rolling update: maxUnavailable 0, maxSurge 25%
  PreStop: sleep 5s (drain in-flight requests)

Failure modes:
  Metrics-server absent → collector skips metrics, continues
  KEDA absent          → falls back to HPA (no scale-to-zero)
  Registry unreachable → build fails, Function stays on last Revision
  Operator crash       → pods keep running, no new deploys until leader re-elected
```
