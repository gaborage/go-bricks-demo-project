# Code & Runtime Tour

New to this codebase? Follow this tour to understand how everything fits together.

## Code Tour (15-20 minutes)

Explore the code in this order:

1. **[cmd/api/main.go](../cmd/api/main.go)** - Application entry point
   - See how `app.NewWithOptions()` bootstraps the framework, and how [route_policy.go](../cmd/api/route_policy.go) vetoes a mis-marked simulator route before the listener opens
   - Note `getModulesToLoad()` - how modules are registered
   - Observe fail-fast pattern with fatal logging

2. **[internal/modules/products/module.go](../internal/modules/products/module.go)** - Module implementation
   - How modules implement `app.Module` interface
   - Dependency injection via `Init(deps *app.ModuleDeps)`
   - Module wiring: repository → service → handler chain
   - Route registration in `RegisterRoutes()`
   - `job/report_job.go` — the scheduled report under a PostgreSQL advisory lock on a pinned `db.Session` (see [Scheduled Job Under an Advisory Lock](SHOWCASE_PATTERNS.md#scheduled-job-under-an-advisory-lock-database-session)); `make advisory-lock-demo` ([scripts/advisory-lock-demo.sh](../scripts/advisory-lock-demo.sh)) races two replicas for it

3. **[internal/modules/products/handlers/](../internal/modules/products/handlers/)** - HTTP handlers
   - Request validation
   - Service method calls
   - Error handling and status codes
   - Structured logging

4. **[internal/modules/products/repository/](../internal/modules/products/repository/)** - Data access layer
   - Context-aware database access via `getDB(ctx)`
   - Type-safe Filter API usage
   - Query builder patterns (`Select`, `Where`, `ToSQL()`)

5. **[internal/modules/legacy/](../internal/modules/legacy/)** - Raw response module
   - Demonstrates `WithRawResponse()` route option
   - Reuses products service/repository (cross-module dependency)
   - Compare route registration with products module to see the difference

6. **[internal/modules/shared/](../internal/modules/shared/)** - Shared bricks
   - `secrets/` - Multi-tenant AWS Secrets Manager integration
   - Reusable cross-cutting capabilities

7. **[internal/modules/webhooks/](../internal/modules/webhooks/)** - Webhooks module (KeyStore demo)
   - Uses `deps.KeyStore.PrivateKey()` / `PublicKey()` for RSA signing
   - Simple sign/verify HTTP endpoints
   - See `service/signing_service.go` for the core KeyStore usage

8. **[internal/modules/tokens/](../internal/modules/tokens/)** - Tokens module (JOSE middleware demo)
   - `handlers/handlers.go` declares `jose:`-tagged request/response structs that drive the inbound + outbound middleware
   - Every PAN-bearing request struct implements `logger.Redactor` (value receiver), so a filtered logger handed one whole renders only `{"last4":"…"}`; `handlers/pan_redaction_test.go` pins all four
   - `service/relay_service.go` wires `httpclient.WithJOSE(...)` for the outbound `JOSETransport`
   - In-process peer simulator with the inverse policy makes the demo self-contained
   - `service/mle_relay_service.go` and `service/vts_issuer_relay_service.go` are the other two seal modes (bare JWE behind `VisaMLEEnvelope`; JWS-of-JWE with an explicit `PS256`); `service/vts_issuer_peer_simulator.go` is the one simulator wired as an `http.RoundTripper` via `WithTransport` instead of a `/__sim/` route
   - `make seal-payload` / `make seal-mle` ([scripts/seal-payload.sh](../scripts/seal-payload.sh)) mint nested JWE-of-JWS and Visa MLE bodies for `curl` with the framework's `seal-payload` CLI, at the go-bricks version in `go.mod`

9. **[internal/modules/payments/](../internal/modules/payments/)** - Payments module (sealed AMQP messages demo)
   - `domain/payment.go` declares the `seal:`-tagged event: one `seal:"subject"` field encrypted, the rest clear
   - `domain.CardDetails` and the HTTP body's `handlers.CardRequest` implement `logger.Redactor`, so a card (or the event or request that holds it) handed to a filtered logger renders `{last4}` and never the PAN, expiry or holder
   - `module.go` shows the classic typed lane — `DeclareTypedPublisher` + `DeclareTypedConsumerWithMeta`, the quorum DLQ pair (explicit `DeadLetterSpec.QueueType`; quorum is the v0.64.0 default, see Troubleshooting for the retained-volume trap) and the consumerless `payments.authorized.tap` queue
   - `service/service.go` mints the order id and publishes once behind `messaging.EventPublisher[T]`; `module.go`'s handler dedups the delivery through `inbox.ProcessOnce` on `Meta.DedupKey()`
   - `make show-sealed-message` proves the PAN never reaches the broker, then opens the same bytes with `open-event` (consumer keys, card still `"<redacted>"`)
   - `make demo-consumer-readiness` ([scripts/consumer-readiness-demo.sh](../scripts/consumer-readiness-demo.sh)) stalls this module's `payments.authorized` consumer until `/ready` fails closed (see [Consumer-Aware Readiness](SHOWCASE_PATTERNS.md#consumer-aware-readiness-messagingconsumerscritical))
   - `make redeclare-demo` ([scripts/topology-repair-demo.sh](../scripts/topology-repair-demo.sh)) deletes `payment-events` under the live app and watches the next publish repair it; `make loadtest-topology-repair` ([loadtests/topology-repair.ts](../loadtests/topology-repair.ts)) measures the same under load (see [Topology Self-Repair](SHOWCASE_PATTERNS.md#topology-self-repair-exchange-loss-go-bricks-v0670--v0690))

10. **[internal/modules/activity/](../internal/modules/activity/)** - Activity module (RabbitMQ super-stream demo)
    - `module.go` carries the `messaging/streams` import that opts the lane in (ADR-091) and holds the `DeclareStreams` topology: super stream, publisher handle, typed consumer
    - `domain/` declares `ProductActivity`, the `validate`-tagged struct the typed consumer decodes into
    - `service/` holds the projection (per-product counts, per-partition counts, last-50 ring) — goroutine-safe because partitions deliver concurrently, idempotent because delivery is at-least-once
    - `handlers/` serves `GET /api/v1/products/activity` and the guarded `POST /api/v1/__sim/streams/poison`
    - Products publishes into it via the `ActivityRecorder` seam — interface and payload declared in `products/service` (the consumer owns the contract), adapted onto `activity/domain` in `module.go`, wired in [cmd/api/main.go](../cmd/api/main.go) — best-effort, WARN on failure

11. **[config.yml](../config.yml)** + **[config.development.yaml](../config.development.yaml)** - Configuration (base + development overlay)
    - Base: outbox configuration (poll interval, batch size, retention), inbox, scheduler, log filter
    - Base: the commented-out `messaging.seal.active` selector (rotation story)
    - Overlay: KeyStore configuration (DER file paths for RSA keys, including the sealing generations)
    - `messaging.streams` — stream URI (port 5552), `addressresolver` for Docker port mapping, and the lowered `offsetstore.countbeforestorage`
    - See `make generate-keys` for key generation

12. **[wiki/MULTI_TENANT_MIGRATION_DEMO.md](MULTI_TENANT_MIGRATION_DEMO.md)** - Multi-tenant migration tooling (schema-per-tenant via `go-bricks-migrate`)
    - `make migrate-multitenant-verdict` ([scripts/migrate-verdict-demo.sh](../scripts/migrate-verdict-demo.sh)) runs `go-bricks-migrate validate --json` three ways and prints exit codes 0 / 2 / 1 beside the `clean` / `nothing_attempted` / `fleet_split` summary records (ADR-115); read-only, nothing is migrated
    - `make migrate-multitenant-check-roles` builds [cmd/check-tenant-roles](../cmd/check-tenant-roles/main.go), which logs in as each tenant's own role (read-only) and calls `migration.CheckPGRoleFloor`: exit 0 when every role sits at the floor, 1 when one holds an attribute above it or cannot be checked, 2 when nothing was checked. It dials `PG_HOST`/`PG_PORT`, so point those at the demo Postgres first

13. **[internal/modules/partnerfeed/](../internal/modules/partnerfeed/)** - Partner feed module (external exchange demo, off by default)
    - `module.go` reads `custom.partnerfeed.enabled` in `Init` and, when on, calls `DeclareExternalExchange("partner-events")`: a name-only reference that every declare pass verifies passively and never creates (ADR-119). The queue, its quorum DLQ pair and the binding are declared normally.
    - `domain/stock.go` declares `StockUpdated`, the partner's `validate`-tagged contract, and the topology names. Its trap comment explains why no module in this process may also declare `partner-events`.
    - The typed consumer runs one worker, which keeps a SKU's updates in order, and only logs, so a redelivery is harmless.
    - [config.yml](../config.yml) carries the switch and `messaging.declare.externalwait` commented out, with the startupProbe sizing caveat.
    - `make external-exchange-demo` shows the broker 404 abort, the `messaging.declare.externalwait` wait, and consumption.

14. **[internal/modules/analytics/](../internal/modules/analytics/)** - Analytics module (named databases demo)
    - `module.go` resolves the `analytics` database with `deps.DBByName(ctx, "analytics")` instead of `deps.DB(ctx)`; it is the second PostgreSQL instance (port 5433 in the base compose file) that the `databases.analytics` sections describe: its shape and its own session timezone (`Asia/Tokyo`) in [config.yml](../config.yml), its local connection in [config.development.yaml](../config.development.yaml)
    - `handlers/` serves `POST /api/v1/analytics/views`, `GET /api/v1/analytics/views/:productId` and `GET /api/v1/analytics/views`
    - `make migrate-analytics` applies its schema (Flyway, `--profile migrations`)

15. **[internal/modules/logproof/](../internal/modules/logproof/)** - Logproof module (masked paths and correlated framework lines, off by default)
    - `module.go` registers its routes only when the opt-in `custom.logproof.enabled` (env `CUSTOM_LOGPROOF_ENABLED`) is true **and** `deps.Config.App.IsDevelopment()`, because one of them panics on purpose and development is the framework default and the Dockerfile's `APP_ENV`, so the environment alone is no guard
    - `handlers/handlers.go` holds the three `/__sim/observability/...` routes, each tagged `"simulator"`; the WARN handler logs through `logger.WithContext`, which puts the request's `correlation_id` and `action_id` on its line
    - `server_logs_test.go` boots a real `server.New` on a loopback port, captures its JSON log and asserts the masked `url.path`, the escalated access lines and the `Panic recovered` correlation, with no infrastructure
    - `make log-correlation-demo` ([scripts/log-correlation-demo.sh](../scripts/log-correlation-demo.sh)) proves the same against the full app (see [Masked Paths and Correlated Framework Lines](SHOWCASE_PATTERNS.md#masked-paths-and-correlated-framework-lines-go-bricks-v0730))

16. **[cmd/tenant-family-demo/](../cmd/tenant-family-demo/main.go)** + **[internal/modules/partnerportal/](../internal/modules/partnerportal/)** - Multi-tenant binary (tenant-owned route families, no infrastructure)
    - `main.go` boots `app.NewWithOptions` with its own `ConfigLoader` over [cmd/tenant-family-demo/config.yaml](../cmd/tenant-family-demo/config.yaml) and the shared simulator veto from [internal/routepolicy](../internal/routepolicy/policy.go)
    - `partnerportal/module.go` branches on `deps.Config.Multitenant.Enabled`: off, it registers nothing; on, it mounts the `/partner/v2` family with `server.TenantOwnedGroup`, two seat routes and the token simulator
    - `partnerportal/tenant.go` wraps `auth.TenantClaim` with a `HasTenant` existence check, so an unheld tenant answers 403 instead of the framework's 400
    - `cmd/tenant-family-demo/main_test.go` boots the App in-process up to the route-table hook to prove trespass and global-middleware refusals
    - `make tenant-family-demo` ([scripts/tenant-family-demo.sh](../scripts/tenant-family-demo.sh)) runs every behavior against a real instance (see [Tenant-Owned Route Families](SHOWCASE_PATTERNS.md#tenant-owned-route-families-separate-multi-tenant-binary))

17. **[internal/modules/alerts/](../internal/modules/alerts/)** + **[cmd/phone-demo/](../cmd/phone-demo/main.go)** - Alerts module (WebSocket demo) and its dummy phone
    - `handlers/session.go` is the whole WebSocket side: `open` refuses or accepts, `Poll` sends pending alerts, `Receive` stores acknowledgements
    - `handlers/server_test.go` connects a client to a real server on a loopback port, with no infrastructure
    - `make live-alerts-demo` ([scripts/live-alerts-demo.sh](../scripts/live-alerts-demo.sh)) proves it end to end (see [WebSocket Routes](SHOWCASE_PATTERNS.md#websocket-routes-live-alerts))

## Runtime Tour (15-20 minutes)

Experience the application running:

1. **Bootstrap environment:**
   ```bash
   make dev  # Starts docker-up, runs all migrations, regenerates the keys in certs/
   ```

2. **Start application:**
   ```bash
   make run  # Build and start the API server
   ```

3. **Exercise endpoints:**
   ```bash
   # Health checks
   curl http://localhost:8080/api/v1/health
   curl http://localhost:8080/api/v1/ready

   # Products CRUD
   curl "http://localhost:8080/api/v1/products?page=1&pageSize=10"
   curl http://localhost:8080/api/v1/products/1

   # Or use the test script
   make test-products-api
   ```

4. **Review telemetry:**
   - **Logs:** Check terminal for structured JSON logs with trace IDs
   - **Metrics:** Open http://localhost:9090 (Prometheus) → Graph → search `http_server_request_duration` (needs the export enabled, see step 5)
   - **Traces:** Open http://localhost:3000 (Grafana) → Explore → Tempo → search recent traces
   - **Dashboards:** http://localhost:3000/d/go-bricks-overview

5. **Inspect generated metrics:**
   ```bash
   # The app pushes metrics over OTLP only; it serves no /metrics. config.development.yaml
   # has no observability block, so stop the API from step 2 (Ctrl+C) and start it again
   # with the export on (Alloy listens on 4317):
   OBSERVABILITY_ENABLED=true OBSERVABILITY_SERVICE_NAME=go-bricks-demo-project \
   OBSERVABILITY_TRACE_ENDPOINT=localhost:4317 OBSERVABILITY_TRACE_PROTOCOL=grpc OBSERVABILITY_TRACE_INSECURE=true \
   OBSERVABILITY_METRICS_ENDPOINT=localhost:4317 OBSERVABILITY_METRICS_PROTOCOL=grpc OBSERVABILITY_METRICS_INSECURE=true \
   make run
   ```

   `make run` keeps its terminal, so query from another one while the API runs. Alloy
   remote-writes the metrics to Prometheus under `job="go-bricks-demo-project"`:

   ```bash
   curl -sG http://localhost:9090/api/v1/label/__name__/values \
     --data-urlencode 'match[]={job="go-bricks-demo-project"}' | jq
   ```

6. **Run load test:**
   ```bash
   make loadtest-smoke  # 30-second quick validation
   # Watch metrics in Grafana update in real-time
   ```

After this tour, you'll understand the module system, dependency injection, observability integration, and how to extend the showcase with new capabilities.
