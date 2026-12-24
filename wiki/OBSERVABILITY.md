# Observability & Monitoring

The project supports **two observability stacks** that can be switched using Docker Compose profiles:

## Local Stack (Prometheus + Grafana + Tempo + Loki)

**Best for:** Local development with immediate feedback (< 30 seconds vs. 10-15 min cloud delay)

**Start** (from the repository root; the root `.env` supplies `NEW_RELIC_LICENSE_KEY`, which compose interpolates for every profile):
```bash
make docker-up-local
# Or manually:
docker-compose -f etc/docker/docker-compose.yml --env-file .env --profile local up -d
```

**Access:**
- Prometheus: http://localhost:9090 (metrics storage)
- Grafana: http://localhost:3000 (admin/admin) - **Dashboards pre-loaded!**
- Tempo: http://localhost:3200 (distributed tracing backend)
- Grafana Drilldown → Traces: DataDog-like trace exploration (queryless!)
- Loki: http://localhost:3100 (log aggregation)

**Features:**
- **Metrics** pushed by the app over OTLP to Grafana Alloy (host port 4317), which remote-writes them to Prometheus. The app serves no `/metrics` and nothing scrapes it: go-bricks has no Prometheus pull exporter
- **Distributed tracing** with Tempo (DataDog APM-like capabilities)
- **APM metrics generation** - Automatic RED metrics from traces (like DataDog!)
- **Service graphs** - Visual service topology and dependencies
- **TraceQL** - Powerful query language for trace analysis
- **Log aggregation** with Loki (via Grafana Alloy)
- **Pre-built dashboards** (see Dashboard section below)
- Auto-provisioned Grafana datasources with **log ↔ trace correlation**
- No cloud dependency (work offline)

## Pre-built Grafana Dashboards

The local stack includes two production-ready dashboards:

**1. Application Overview** (`Go Bricks - Application Overview`)
- **Golden Signals:** Request rate, P95 latency, error rate, DB query time
- **Response Time Percentiles:** p50, p95, p99 over time
- **Request Rate by Endpoint:** Track traffic distribution
- **Database Performance:** Query latency by operation type (select, insert, update, delete)
- **HTTP Status Distribution:** Visualize 2xx, 4xx, 5xx responses
- **Live Application Logs:** Tail logs directly in the dashboard
- **Go Runtime Metrics (OTel):** Memory usage, goroutines, CPU, GC performance, file descriptors
- **Advanced Go Metrics:** GOMEMLIMIT, GOMAXPROCS, GOGC config, GC heap goal, scheduler latency, allocation rates

**OTel Runtime Metrics Support:**
The dashboard now uses OpenTelemetry semantic conventions for Go runtime metrics:
- Memory metrics: `gobricks_go_memory_used` (with type labels), `gobricks_go_memory_limit`, `gobricks_go_memory_allocated`
- Goroutine metrics: `gobricks_go_goroutine_count`
- GC metrics: `gobricks_go_memory_gc_goal`, existing `go_gc_duration_seconds`
- Config metrics: `gobricks_go_processor_limit` (GOMAXPROCS), `gobricks_go_config_gogc`
- Scheduler metrics: `gobricks_go_schedule_duration` (histogram)
- Allocation metrics: `gobricks_go_memory_allocations` (count)
- All panels include fallback to legacy `go_memstats_*` metrics for backward compatibility

**2. Error Analysis** (`Go Bricks - Error Analysis`)
- **HTTP Error Rate:** Track 4xx/5xx errors by endpoint over time
- **Error Count by Status Code:** Bar chart of total errors
- **Success Rate Gauge:** Real-time SLA tracking
- **Error Logs Stream:** Live error-level logs with JSON parsing
- **Top Error Endpoints:** Identify problematic routes
- **Log Volume by Level:** Visualize log distribution (info, warn, error)

**Access dashboards:**
1. Open Grafana: http://localhost:3000
2. Navigate to **Dashboards** → **Go Bricks** folder
3. Or use direct links:
   - Overview: http://localhost:3000/d/go-bricks-overview
   - Errors: http://localhost:3000/d/go-bricks-errors

**Dashboard features:**
- **Auto-refresh:** Every 10 seconds
- **Log → Trace correlation:** Click trace_id in logs to jump to Tempo trace
- **Trace → Log correlation:** Navigate from trace to related logs seamlessly
- **Customizable:** Edit and save your own versions

## Cloud Stack (New Relic)

**Best for:** Production-like monitoring and APM

**Setup:**
1. Get New Relic license key from https://one.newrelic.com/launcher/api-keys-ui.api-keys-launcher
2. Create `.env` file in project root:
   ```bash
   NEW_RELIC_LICENSE_KEY=your_license_key_here
   NEW_RELIC_REGION=US  # or EU
   ```
3. Start stack:
   ```bash
   make docker-up-newrelic
   # Or manually, from the repository root:
   docker-compose -f etc/docker/docker-compose.yml --env-file .env --profile newrelic up -d
   ```

**Access:**
- New Relic One: https://one.newrelic.com/nr1-core
- APM & Services: https://one.newrelic.com/nr1-core?filters=(domain%20IN%20('APM'))
- Service name: `go-bricks-demo-project`

## Switching Observability Stacks

```bash
# From the repository root. Stop current stack (make docker-down also removes the volumes)
docker-compose -f etc/docker/docker-compose.yml --env-file .env down

# Start desired stack
make docker-up-local       # For Prometheus/Grafana/Loki/Tempo
make docker-up-newrelic    # For New Relic
```

**Note:** The application doesn't need a restart when switching: both collectors listen on `localhost:4317`. It sends nothing until telemetry export is turned on.

## Log Collection Architecture

With OTLP export on, logs go from the app to Grafana Alloy (port 4317) and on to Loki. Two settings gate it: `observability.enabled`, which `config.development.yaml` leaves off, and `observability.logs.endpoint`, which the framework defaults to `stdout`. So the variables in the [Runtime Tour](CODE_TOUR.md#runtime-tour-15-20-minutes) export traces and metrics but not logs. To export logs too, export these before the Runtime Tour command:

```bash
export OBSERVABILITY_LOGS_ENDPOINT=localhost:4317 OBSERVABILITY_LOGS_PROTOCOL=grpc OBSERVABILITY_LOGS_INSECURE=true
```

`logs.insecure` does not inherit from the trace setting, so it must be set for the plaintext local collector.

Filter on the `service_name` and `level` labels, as the dashboards do. The framework also marks each record with `log.type` (`action` for one summary per HTTP request and, since go-bricks v0.75.0, one per consumed message; `trace` for application logs), but as a log-record attribute. The Alloy config looks for it among the resource attributes, so it does not become a `log_type` label. To count HTTP requests only, also require `http.route`: a consumed message's record has none. Each `payments.authorized` message now adds one exported record.

Since v0.75.0 the database, messaging and cache managers log through the same export, so slow-query and reconnect lines reach Loki too. Keep `database.query.log.parameters` off outside development: with it on, bind values would reach the log backend.

## Querying Logs in Grafana

**LogQL query examples:**

```logql
# Error-level logs
{service_name="go-bricks-demo-project", level="ERROR"}

# Search for specific text
{service_name="go-bricks-demo-project"} |= "database connection failed"

# Error logs per second
sum(rate({service_name="go-bricks-demo-project", level="ERROR"} [5m]))
```

**Tip:** Use **Explore** view in Grafana for ad-hoc log queries, or use pre-built dashboard panels.

## Available Metrics

```promql
# HTTP server metrics (namespace: gobricks_)
gobricks_http_server_request_duration_seconds_bucket
gobricks_http_server_request_body_size_bytes_bucket
gobricks_http_server_response_body_size_bytes_bucket

# Example queries:
rate(gobricks_http_server_request_duration_seconds_count[5m])  # RPS
histogram_quantile(0.95, rate(...[5m]))                        # p95 latency
```
