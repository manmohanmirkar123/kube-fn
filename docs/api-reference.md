# API Reference

Base URL: `http://<gateway-host>/v1`

All management endpoints require authentication unless `auth.mode` is set to `none`.  
Authentication: `Authorization: Bearer <jwt-or-api-key>`

---

## Functions

### List functions

```
GET /v1/namespaces/{namespace}/functions
```

**Response 200**

```json
[
  {
    "name": "my-api",
    "namespace": "default",
    "runtime": "python3.11",
    "handler": "app.handler",
    "status": "Ready",
    "readyReplicas": 2,
    "url": "https://my-api.default.fn.example.com",
    "currentRevision": "my-api-7d4f9b",
    "createdAt": "2024-01-15T10:00:00Z",
    "updatedAt": "2024-01-15T10:05:00Z"
  }
]
```

---

### Get function

```
GET /v1/namespaces/{namespace}/functions/{name}
```

**Response 200**

```json
{
  "name": "my-api",
  "namespace": "default",
  "runtime": "python3.11",
  "handler": "app.handler",
  "image": "registry/my-api@sha256:abc123",
  "memory": "256Mi",
  "timeout": 30,
  "status": "Ready",
  "readyReplicas": 1,
  "url": "https://my-api.default.fn.example.com",
  "currentRevision": "my-api-7d4f9b",
  "previousRevision": "my-api-3a1c2e",
  "scaling": {
    "minReplicas": 0,
    "maxReplicas": 10,
    "scaleToZero": true,
    "cooldownSeconds": 60,
    "provider": "keda"
  },
  "env": {
    "LOG_LEVEL": "info",
    "APP_ENV": "production"
  },
  "revisions": [
    {"name": "my-api-7d4f9b", "number": 3, "active": true,  "traffic": 100},
    {"name": "my-api-3a1c2e", "number": 2, "active": false, "traffic": 0},
    {"name": "my-api-1b0d1f", "number": 1, "active": false, "traffic": 0}
  ],
  "conditions": [
    {"type": "Ready", "status": "True", "reason": "DeploymentAvailable"}
  ],
  "createdAt": "2024-01-15T10:00:00Z",
  "updatedAt": "2024-01-15T10:05:00Z"
}
```

---

### Create / update function

```
PUT /v1/namespaces/{namespace}/functions/{name}
Content-Type: application/json
```

**Request body** (all fields optional except `runtime` and `handler`):

```json
{
  "runtime": "python3.11",
  "handler": "app.handler",
  "image": "myregistry/my-api:v2",
  "memory": "512Mi",
  "timeout": 60,
  "scaling": {
    "minReplicas": 1,
    "maxReplicas": 20,
    "scaleToZero": false,
    "cooldownSeconds": 120,
    "provider": "keda"
  },
  "env": [
    {"name": "LOG_LEVEL", "value": "debug"}
  ],
  "secrets": [
    {"name": "app-secrets", "env": "DATABASE_URL"}
  ],
  "triggers": [
    {
      "type": "http",
      "http": {"path": "/", "methods": ["GET", "POST"], "cors": true}
    }
  ],
  "traffic": [
    {"revisionName": "my-api-7d4f9b", "percent": 90},
    {"revisionName": "my-api-3a1c2e", "percent": 10}
  ]
}
```

**Response 200** — same as Get function.

---

### Delete function

```
DELETE /v1/namespaces/{namespace}/functions/{name}
```

Cascades: deletes all Revisions, Deployments, Services, Ingress rules, and KEDA ScaledObjects.

**Response 204** — no body.

---

### Get function status

```
GET /v1/namespaces/{namespace}/functions/{name}/status
```

**Response 200**

```json
{
  "name": "my-api",
  "status": "Ready",
  "readyReplicas": 2,
  "url": "https://my-api.default.fn.example.com",
  "conditions": [
    {"type": "Ready", "status": "True", "reason": "DeploymentAvailable", "lastTransitionTime": "2024-01-15T10:05:00Z"}
  ]
}
```

---

### Scale function

```
POST /v1/namespaces/{namespace}/functions/{name}/scale
Content-Type: application/json
```

**Request body**

```json
{"replicas": 5}
```

Set `replicas` to `0` to scale to zero immediately (overrides KEDA cooldown).

**Response 200**

```json
{"name": "my-api", "replicas": 5, "message": "scaled"}
```

---

### Rollback function

```
POST /v1/namespaces/{namespace}/functions/{name}/rollback
Content-Type: application/json
```

**Request body** (optional — defaults to previous revision)

```json
{"revisionName": "my-api-3a1c2e"}
```

Shifts 100% of traffic to the target revision.

**Response 200**

```json
{
  "name": "my-api",
  "previousRevision": "my-api-7d4f9b",
  "currentRevision": "my-api-3a1c2e",
  "message": "traffic shifted to my-api-3a1c2e"
}
```

---

### List revisions

```
GET /v1/namespaces/{namespace}/functions/{name}/revisions
```

**Response 200**

```json
[
  {
    "name": "my-api-7d4f9b",
    "number": 3,
    "image": "registry/my-api@sha256:abc123",
    "phase": "Active",
    "traffic": 100,
    "createdAt": "2024-01-15T10:05:00Z"
  }
]
```

---

### Stream logs

```
GET /v1/namespaces/{namespace}/functions/{name}/logs
```

**Query parameters**

| Parameter | Type | Default | Description |
|-----------|------|---------|-------------|
| `follow` | bool | false | Keep connection open and stream new lines |
| `tail` | int | 100 | Number of recent lines to return |
| `since` | duration | — | Return logs since this duration (e.g. `1h`, `30m`) |
| `container` | string | fn | Container name |

**Response** — `text/plain` stream, one log line per chunk. Use `follow=true` for live tail.

---

### List events

```
GET /v1/namespaces/{namespace}/functions/{name}/events
```

**Response 200**

```json
[
  {
    "type": "Warning",
    "reason": "BackOff",
    "message": "Back-off restarting failed container",
    "count": 3,
    "firstTime": "2024-01-15T10:01:00Z",
    "lastTime": "2024-01-15T10:03:00Z"
  }
]
```

---

## Builds

### Create build

Typically called by `fn deploy` — uploads source and triggers a build.

```
POST /v1/builds/source
Content-Type: multipart/form-data
```

**Form fields**

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `source` | file | yes | `.tar.gz` of the function source directory |
| `name` | string | yes | Function name |
| `namespace` | string | yes | Target namespace |
| `runtime` | string | yes | Runtime identifier |
| `handler` | string | yes | Handler path (e.g. `app.handler`) |
| `builder` | string | no | `kaniko` (default) or `buildpacks` |
| `noCache` | bool | no | Disable build cache |
| `tag` | string | no | Image tag (default: git SHA or timestamp) |

**Response 202**

```json
{
  "buildId": "build-abc123",
  "status": "Pending",
  "message": "build queued"
}
```

---

### Get build status

```
GET /v1/builds/{buildId}
```

**Response 200**

```json
{
  "buildId": "build-abc123",
  "functionName": "my-api",
  "namespace": "default",
  "phase": "Pushed",
  "image": "registry/my-api@sha256:def456",
  "startTime": "2024-01-15T10:04:00Z",
  "completionTime": "2024-01-15T10:04:55Z",
  "durationSeconds": 55
}
```

Phase values: `Pending` → `Building` → `Pushed` | `Failed`

---

### Stream build logs

```
GET /v1/builds/{buildId}/logs
```

**Response** — `text/plain` stream of build output (Kaniko / Buildpacks stdout).

---

## Health

```
GET /healthz   → 200 {"status":"ok"}
GET /readyz    → 200 {"status":"ok"} | 503 (during startup)
GET /metrics   → Prometheus text format
```

---

## fn.yaml Reference

The `fn.yaml` file in your project root drives `fn deploy`. All fields:

```yaml
# Required
name: my-function          # Function name (DNS-safe, 3-63 chars)
runtime: python3.11        # python3.11 | python3.12 | nodejs18 | nodejs20
                           # go1.21 | go1.22 | java17 | java21
                           # ruby3.2 | rust1.76 | wasm
handler: app.handler       # module.function (Python/JS) or package.Func (Go)

# Optional
memory: 256Mi              # Memory limit (default: 256Mi)
timeout: 30                # Request timeout in seconds (default: 30, max: 900)

scaling:
  minReplicas: 0           # 0 = scale to zero (default: 0)
  maxReplicas: 10          # Maximum replicas (default: 10)
  scaleToZero: true        # Enable scale-to-zero via KEDA (default: true)
  cooldownSeconds: 60      # Idle seconds before scaling to zero (default: 60)
  provider: keda           # hpa | keda (default: keda)

env:                       # Static environment variables
  KEY: value
  ANOTHER_KEY: another_value

secrets:                   # Inject from Kubernetes Secrets
  - name: my-k8s-secret   # Name of the Kubernetes Secret
    env: MY_ENV_VAR        # Environment variable name in the container

triggers:
  - type: http             # HTTP trigger (always present if not event-only)
    http:
      path: /              # URL path prefix (default: /)
      methods: [GET, POST] # Allowed HTTP methods
      cors: true           # Enable CORS headers
      auth: true           # Require authentication (default: true)

  - type: kafka
    kafka:
      brokers: [kafka:9092]
      topic: my-topic
      consumerGroup: my-fn
      lagThreshold: 100    # KEDA trigger threshold
      sasl:
        mechanism: SCRAM-SHA-512
        user: myuser
        passwordSecretRef:
          name: kafka-creds
          key: password
      tls: true

  - type: nats
    nats:
      servers: [nats://nats:4222]
      subject: orders.*
      queueGroup: my-fn

  - type: cron
    cron:
      schedule: "0 2 * * *"  # Standard cron expression
      timezone: UTC
      concurrencyPolicy: Forbid  # Allow | Forbid | Replace

  - type: webhook
    webhook:
      path: /webhook/github
      secret: my-webhook-secret   # HMAC-SHA256 validation

build:
  builder: kaniko          # kaniko | buildpacks (default: kaniko)
  registryURL: ""          # Override registry (default: cluster registry)
  cache: true              # Enable build cache (default: true)
  cacheFrom: []            # Additional cache sources
  dockerfile: auto         # auto (generated) | path/to/Dockerfile
  buildArgs:
    ARG_NAME: value

traffic:                   # Canary / traffic split (managed by fn rollout)
  - revisionName: my-fn-abc123
    percent: 90
  - revisionName: my-fn-def456
    percent: 10
```

---

## Error responses

All errors follow:

```json
{
  "error": "short machine-readable code",
  "message": "human-readable description",
  "details": {}
}
```

| HTTP status | Error code | Meaning |
|-------------|-----------|---------|
| 400 | `invalid_request` | Malformed JSON or missing required field |
| 401 | `auth_required` | Missing or invalid token |
| 403 | `forbidden` | Token valid but lacks permission |
| 404 | `not_found` | Function, revision, or build not found |
| 409 | `conflict` | Function already exists (use PUT to update) |
| 422 | `invalid_spec` | Spec fails CRD validation |
| 500 | `internal_error` | Unexpected server error |
| 503 | `unavailable` | Gateway starting up or Kubernetes unreachable |
