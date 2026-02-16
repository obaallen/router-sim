# router-sim

A local request router simulator with 3 backend servers and 1 router. Built with Go 1.22+ and the standard library only.

## Quick Start

### 1. Start the 3 backends (in separate terminals)

```bash
go run ./cmd/backend -port 9001 -name backend-1
go run ./cmd/backend -port 9002 -name backend-2
go run ./cmd/backend -port 9003 -name backend-3
```

With optional flags (latency simulation, random failures):

```bash
go run ./cmd/backend -port 9001 -name backend-1 -minDelayMs 10 -maxDelayMs 50
go run ./cmd/backend -port 9002 -name backend-2 -minDelayMs 20 -maxDelayMs 100 -failPct 5
go run ./cmd/backend -port 9003 -name backend-3 -minDelayMs 5 -maxDelayMs 30
```

### 2. Start the router

```bash
go run ./cmd/router
```

By default the router listens on `:8080`. Use `-listen :8081` to change.

## curl Examples

### Round-robin (default)

Sequential requests distribute across backends:

```bash
curl -s http://localhost:8080/ -v
curl -s http://localhost:8080/ -v
curl -s http://localhost:8080/ -v
```

Each response includes `X-Upstream`, `X-Route-Reason: default+round-robin`, and `X-Routed-By: router-sim`.

### Path-based routing (inferred from URL)

Requests to path prefixes route to the matching team's backend:

```bash
curl -s http://localhost:8080/payments/charge -v    # → backend-1 (payments)
curl -s http://localhost:8080/inventory/stock -v    # → backend-2 (inventory)
curl -s http://localhost:8080/search/query -v       # → backend-3 (search)
```

Response will show `X-Route-Reason: path-prefix+round-robin` and `X-Upstream` matching the service.

### X-Target: explicit backend or service (when path is unknown)

Force a specific backend by name, or target a service by name:

```bash
# By backend name
curl -s http://localhost:8080/ -H "X-Target: backend-2" -v
curl -s http://localhost:8080/ -H "X-Target: backend-3" -v

# By service name (user knows "payments" but not the path)
curl -s http://localhost:8080/ -H "X-Target: payments" -v   # → backend-1
curl -s http://localhost:8080/ -H "X-Target: inventory" -v  # → backend-2
curl -s http://localhost:8080/ -H "X-Target: search" -v     # → backend-3
```

Response will show `X-Route-Reason: x-target` and `X-Upstream` matching the requested backend.

### X-Tenant: stable routing by tenant

Same tenant always routes to the same backend (deterministic hashing):

```bash
curl -s http://localhost:8080/ -H "X-Tenant: tenant-A" -v
curl -s http://localhost:8080/ -H "X-Tenant: tenant-A" -v   # same backend
curl -s http://localhost:8080/ -H "X-Tenant: tenant-B" -v   # possibly different
```

Response will show `X-Route-Reason: tenant-hash`.

### Metrics and backends

```bash
curl -s http://localhost:8080/metrics | jq
curl -s http://localhost:8080/backends | jq
curl -s http://localhost:8080/debug/vars
```

Example `/metrics` output:

```json
{
  "uptime": 42.5,
  "total_requests": 100,
  "total_errors": 2,
  "total_retries": 1,
  "latency_p50_ns": 25000000,
  "latency_p95_ns": 95000000,
  "latency_p99_ns": 120000000,
  "backend_counts": {"backend-1": 34, "backend-2": 33, "backend-3": 33}
}
```

Example `/backends` output:

```json
[
  {"name": "backend-1", "url": "http://127.0.0.1:9001", "healthy": true, "inflight": 0, "consecutive_failures": 0},
  {"name": "backend-2", "url": "http://127.0.0.1:9002", "healthy": true, "inflight": 1, "consecutive_failures": 0},
  {"name": "backend-3", "url": "http://127.0.0.1:9003", "healthy": true, "inflight": 0, "consecutive_failures": 0}
]
```

## Backend Flags

| Flag        | Default | Description                              |
|-------------|---------|------------------------------------------|
| `-port`     | 9001    | Port to listen on                        |
| `-name`     | backend-1 | Backend name in responses              |
| `-failPct`  | 0       | Percentage of requests to return 503     |
| `-minDelayMs` | 0     | Minimum simulated latency (ms)           |
| `-maxDelayMs` | 100   | Maximum simulated latency (ms)           |

## Router Flags

| Flag        | Default | Description                                      |
|-------------|---------|--------------------------------------------------|
| `-listen`   | :8080   | Address to listen on                             |
| `-timeoutMs`| 800     | Upstream request timeout (ms)                    |
| `-retries`  | 1       | Number of retries on timeout/5xx/connection err  |
| `-failLimit`| 3       | Consecutive failures before marking unhealthy    |
| `-healthMs` | 1000    | Health check interval (ms)                       |

## Routing Rules (priority order)

1. **X-Target** – If present: route to the named backend (e.g. `backend-2`) or service (e.g. `payments`) if it exists and is healthy
2. **Path prefix** – If no X-Target: infer service from URL (`/payments/*` → payments, `/inventory/*` → inventory, `/search/*` → search)
3. **Default** – Unmatched paths use the full backend pool
4. **X-Tenant** – Within the chosen pool: deterministic hash-based routing
5. **Round-robin** – Fallback within the pool

## Path and service mapping

Default mapping (in `cmd/router/main.go`):

| Path prefix | Service   | Backend   |
|-------------|-----------|-----------|
| `/payments` | payments  | backend-1 |
| `/inventory`| inventory | backend-2 |
| `/search`   | search    | backend-3 |

Edit `pathConfig` in the router to add or change mappings.

## Project Structure

```
router-sim/
├── go.mod
├── cmd/
│   ├── backend/main.go   # Backend server
│   └── router/main.go    # Router server
├── internal/
│   ├── backend/          # Backend pool and health tracking
│   ├── metrics/          # Metrics collection
│   └── router/           # Routing handler chain, path config, pool resolver
└── README.md
```
