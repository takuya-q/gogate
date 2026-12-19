# gogate

Lightweight API Gateway and Reverse Proxy written in Go.

Built to practice networking and concurrency primitives without heavy web frameworks — using only the standard library (`net/http`, `net/http/httputil`, `log/slog`), `yaml.v3` for configuration, and `golang.org/x/time/rate` for token-bucket rate limiting.

## Architecture

```text
                  +-------------------+
                  |   Client (HTTP)   |
                  +---------+---------+
                            |
                            v
                  +-------------------+
                  |   Rate Limiter    | <--- Token Bucket (per IP, TTL cleanup)
                  +---------+---------+
                            |
                            v
                  +-------------------+
                  |   Reverse Proxy   | <--- Segment-aware prefix routing & cached proxies
                  +---------+---------+
                            |
             +--------------+--------------+
             | Round-Robin Load Balancer   | <--- Context-cancelled TCP Health Checks
             +--------------+--------------+
                            |
            +---------------+---------------+
            |                               |
            v                               v
  +-------------------+           +-------------------+
  |  Backend 1 (:8081)|           |  Backend 2 (:8082)|
  +-------------------+           +-------------------+
```

## Key Features

* **Cached Reverse Proxy (`net/http/httputil`)** — pre-parses upstream URLs and caches `*httputil.ReverseProxy` instances at startup using `Rewrite` (`SetURL` + `SetXForwarded`), returning `502 Bad Gateway` on upstream errors. Routes are sorted by longest path first and matched segment-by-segment (`/api1` matches `/api1` and `/api1/items`, not `/api100`).
* **Lock-free Round-Robin (`sync/atomic`)** — distributes traffic across healthy backends using an atomic counter without mutex contention on selection.
* **Active TCP Health Checks (`net.Dialer.DialContext` + `sync.RWMutex`)** — periodically probes upstreams (every 5s by default), removes unreachable nodes from rotation, and exits cleanly via `context.Context` with `defer ticker.Stop()`.
* **IP Rate Limiting with TTL Eviction (`sync.Mutex` + Token Bucket)** — encapsulates visitor state (default: 2 RPS, burst 5) and evicts inactive IP entries (default TTL: 3m) to prevent unbounded memory growth, returning `429 Too Many Requests` when exceeded.
* **Graceful Shutdown** — handles `SIGINT` / `SIGTERM` via `signal.NotifyContext`, cancelling background health-check and cleanup goroutines while draining active HTTP connections within 5 seconds.
* **Structured JSON Logging (`log/slog`)** — logs routing decisions, backend health transitions, upstream failures, and rate-limit events to `stdout`.

## Project Structure

```text
├── cmd/gateway/main.go             # Entrypoint, HTTP server, graceful shutdown
├── internal/
│   ├── balancer/
│   │   ├── balancer.go             # Round-Robin and context-aware TCP health checks
│   │   └── balancer_test.go        # Unit tests (distribution, concurrency, health check)
│   ├── config/
│   │   └── config.go               # YAML configuration loader
│   ├── middleware/
│   │   ├── ratelimit.go            # Per-IP Token Bucket limiter with TTL cleanup
│   │   └── ratelimit_test.go       # Unit tests (burst, isolation, eviction, concurrency)
│   └── proxy/
│       ├── proxy.go                # Segment-aware routing and cached reverse proxies
│       └── proxy_test.go           # Unit tests (routing, prefix matching, 502 handling)
├── config.yaml                     # Routes and upstream configuration
├── Dockerfile                      # Multi-stage Alpine container build
└── .dockerignore
```

## Configuration

Routes and target backends are defined in `config.yaml`:

```yaml
listen_addr: ":8080"
routes:
  - path: "/api1"
    backends:
      - "http://localhost:8081"
      - "http://localhost:8082"
  - path: "/api2"
    backends:
      - "http://localhost:8083"
```

## Running Locally

### 1. Start sample upstream servers
```bash
python3 -m http.server 8081
python3 -m http.server 8082
```

### 2. Run the gateway
```bash
go run ./cmd/gateway
```

### 3. Verify behavior

**Load balancing:**
```bash
curl -I http://localhost:8080/api1
```

**Failover:** stop one upstream server (`Ctrl+C`). Within 5 seconds the gateway logs `"Backend is DOWN"` and routes all requests to the remaining healthy instance.

**Rate limiting:** send a quick burst of requests — after the initial 5, subsequent requests return `429`:
```bash
for i in {1..10}; do curl -s -o /dev/null -w "%{http_code}\n" http://localhost:8080/api1; done
```

## Running Tests & Linter

```bash
go test -race -v ./...
golangci-lint run ./...
```

## Running with Docker

```bash
docker build -t gogate .
docker run --rm -p 8080:8080 -v "$(pwd)/config.yaml:/app/config.yaml:ro" gogate
```
