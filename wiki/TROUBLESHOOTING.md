# Troubleshooting

Symptoms and fixes, mostly from go-bricks upgrades. The per-upgrade decisions are in the `GOBRICKS_V*_UPGRADE.md` records beside this page.

- [DB Password Minimum Length (go-bricks v0.49.0)](#db-password-minimum-length-go-bricks-v0490)
- [Dev CORS Fails Closed (go-bricks v0.50.0)](#dev-cors-fails-closed-go-bricks-v0500)
- [Query Builder Rejects Expressions in `Select` (go-bricks v0.60.0)](#query-builder-rejects-expressions-in-select-go-bricks-v0600)
- [Outbox TableUnusableError on Retained Volume (go-bricks v0.61.0)](#outbox-tableunusableerror-on-retained-volume-go-bricks-v0610)
- [Validation `error.details` Missing (go-bricks v0.61.0)](#validation-errordetails-missing-go-bricks-v0610)
- [DLQ PRECONDITION_FAILED on Retained Broker Volume (go-bricks v0.64.0)](#dlq-precondition_failed-on-retained-broker-volume-go-bricks-v0640)
- [Direct AMQP Publish APIs Removed (go-bricks v0.63.0)](#direct-amqp-publish-apis-removed-go-bricks-v0630)
- [Sealed Dedup Key Is Typed and Bound to Its Delivery (go-bricks v0.65.0 / v0.66.0)](#sealed-dedup-key-is-typed-and-bound-to-its-delivery-go-bricks-v0650--v0660)
- [JOSE Relay Refuses a Plaintext 2xx (go-bricks v0.65.0)](#jose-relay-refuses-a-plaintext-2xx-go-bricks-v0650)
- [AMQP Topology Re-declared on Reconnect (go-bricks v0.65.0)](#amqp-topology-re-declared-on-reconnect-go-bricks-v0650)
- [`/ready` Key `active_consumers` Renamed (go-bricks v0.65.0)](#ready-key-active_consumers-renamed-go-bricks-v0650)
- [Topology Repair Driven by Publishers (go-bricks v0.67.0)](#topology-repair-driven-by-publishers-go-bricks-v0670)
- [Multi-Tenant Migrate CLI Exit Codes and Summary (go-bricks v0.67.0)](#multi-tenant-migrate-cli-exit-codes-and-summary-go-bricks-v0670)
- [PostgreSQL and Cache Config Refusals (go-bricks v0.65.0 / v0.66.0)](#postgresql-and-cache-config-refusals-go-bricks-v0650--v0660)
- [Startup Refused for an Empty `SERVER_PROBES_HOST` (go-bricks v0.68.0)](#startup-refused-for-an-empty-server_probes_host-go-bricks-v0680)
- [`/ready` Body Is Status Only (go-bricks v0.69.0)](#ready-body-is-status-only-go-bricks-v0690)
- [Payment Authorize Returns 500 During a Topology Repair (go-bricks v0.69.0)](#payment-authorize-returns-500-during-a-topology-repair-go-bricks-v0690)
- [Stream Consumer Closed Unexpectedly (go-bricks v0.69.0)](#stream-consumer-closed-unexpectedly-go-bricks-v0690)
- [Observability Config Refused at Startup (go-bricks v0.75.0)](#observability-config-refused-at-startup-go-bricks-v0750)
- [`/_sys` Answers 403 on Loopback (go-bricks v0.75.0)](#_sys-answers-403-on-loopback-go-bricks-v0750)
- [Port Conflicts](#port-conflicts)
- [Database Connection Pool Exhaustion](#database-connection-pool-exhaustion)
- [Slow Query Performance](#slow-query-performance)
- [Grafana Not Showing Logs](#grafana-not-showing-logs)
- [Observability Container Health and Image Pins](#observability-container-health-and-image-pins)

## DB Password Minimum Length (go-bricks v0.49.0)

```bash
# Symptom: app startup or a tenant migration fails with ErrDatabasePasswordTooShort.
# As of go-bricks v0.49.0 (ADR-037), a NON-EMPTY database password shorter than
# 8 bytes fails validation (config.MinDatabasePasswordLength = 8). Empty
# passwords (trust/IAM auth) remain allowed.
#
# The default dev password `postgres` (config.development.yaml) is exactly 8
# bytes — at the floor, zero margin. The multi-tenant demo derives per-tenant
# passwords as `<tenant>_pass` (etc/docker/postgres/multitenant-init.sql +
# config.multitenant.yaml) so even the shortest (acme_pass) is 9 bytes.
# On a RETAINED postgres volume (old `_pw` roles already bootstrapped), just
# re-run `make migrate-multitenant-init` — the bootstrap SQL now re-asserts each
# role's password via ALTER ROLE, migrating `_pw` -> `_pass` without recreating
# the volume.
# Fix: use a password >= 8 bytes, or leave it empty for trust/IAM auth.
```

## Dev CORS Fails Closed (go-bricks v0.50.0)

```bash
# Symptom: after upgrading, a browser client on another origin (e.g. a SPA on
# localhost:3000 calling the API on :8080) is blocked by CORS, and the server
# logs a WARN at startup about wildcard CORS.
# As of go-bricks v0.50.0 (ADR-038), permissive dev wildcard CORS is opt-in.
# The `make run` target sets CORS_DEV_WILDCARD=true to preserve the pre-upgrade
# permissive behavior for local development. To run the binary directly:
CORS_DEV_WILDCARD=true APP_ENV=development ./bin/go-bricks-demo-project
# Production: do NOT use the wildcard — set an explicit allowlist via CORS_ORIGINS.
# curl/k6 and same-origin Grafana are unaffected (no browser CORS enforcement).
```

## Query Builder Rejects Expressions in `Select` (go-bricks v0.60.0)

```bash
# Symptom: a query that built fine before now fails at ToSQL() with
#   invalid select identifier "COUNT(*)": must be a simple or qualified identifier,
#   or a wildcard ("*", "t.*") — use qb.Expr()/Raw() for expressions and aliases
# As of go-bricks v0.60.0 (ADR-082), every identifier door is validated against a
# safe identifier grammar. This bit the products repository's pagination COUNT
# query (internal/modules/products/repository/repository.go).
# Fix: wrap the expression in the declared hatch, and annotate the call site
# with the `// SECURITY: Manual SQL review completed - ...` comment (#1616).
#   qb.Select("COUNT(*)")              ->  qb.Select(qb.MustExpr("COUNT(*)"))
# Note this is a RUNTIME rejection, not a compile error — `go build` stays green,
# so exercise the affected endpoint (GET /api/v1/products?page=1&pageSize=2) after
# upgrading. `OrderBy("created_date DESC")` is unaffected: a bounded ASC/DESC
# direction is part of the grammar.
```

## Outbox TableUnusableError on Retained Volume (go-bricks v0.61.0)

```bash
# Symptom: startup fails with
#   outbox: table "gobricks_outbox" is not usable (missing table or insufficient
#   privileges); run migrations or set outbox.autocreatetable=true: ...
# on a postgres volume that predates the upgrade.
# go-bricks v0.61.0 (ADR-088) reshaped the ledger: rows gained `seq` (identity,
# the drain order) and `lane`, and the relay takes a companion
# gobricks_outbox_leader row FOR UPDATE NOWAIT so exactly one replica drains.
# Framework autocreate only ever CREATEs a MISSING table — it never ALTERs an
# existing one — so flipping autocreatetable back to true does NOT fix this.
# The demo now owns the outbox DDL (outbox.autocreatetable: false).
# Fix: apply the migration that reshapes the ledger.
make migrate   # migrations/V3__upgrade_outbox_ledger.sql

# Alternative (destroys all local data, then re-migrates from scratch):
make docker-down && make dev
```

## Validation `error.details` Missing (go-bricks v0.61.0)

```bash
# Symptom: a 400 from POST /api/v1/products still carries code + message, but the
# details map (validationErrors) is gone, so you can't see WHICH field failed.
# As of go-bricks v0.61.0 (ADR-084), response error.details are gated on
# app.debug: true AND a development environment — the env alone used to be
# enough. Both gates must pass.
# Fix: the demo's dev config now sets app.debug (config.development.yaml).
APP_ENV=development make run   # app.debug: true is already in config.development.yaml
# Production keeps details off on purpose: they render schema facts that a public
# error body should not carry.
```

## DLQ PRECONDITION_FAILED on Retained Broker Volume (go-bricks v0.64.0)

```bash
# Symptom: startup fails declaring payments.authorized / payments.authorized.dlq
# with PRECONDITION_FAILED (inequivalent arg 'x-queue-type').
# As of go-bricks v0.64.0 (ADR-106), DeclareQueueWithDLQ resolves an empty
# DeadLetterSpec.QueueType to QUORUM on both the primary and the parking queue
# (was: broker default, classic). The demo declares this explicitly
# (internal/modules/payments/module.go). RabbitMQ cannot convert a queue type
# in place, so a retained volume holding the old classic queues refuses the
# redeclare.
# Fix: delete both queues (they are demo queues — drain first if you care):
docker exec go-bricks-rabbitmq rabbitmqctl delete_queue payments.authorized
docker exec go-bricks-rabbitmq rabbitmqctl delete_queue payments.authorized.dlq
# then restart the app. Or destroy the volume: make docker-down && make dev
# The same mismatch met at RECONNECT (not startup) is a WARN plus skip-until-restart
# as of v0.65.0 — see "AMQP Topology Re-declared on Reconnect" below.
# Related: the management API reports a quorum queue's `messages` on the ~5s
# stats emission tick — scripts/seal-event-demo.sh polls for DLQ growth instead
# of reading the depth once for exactly this reason.
```

## Direct AMQP Publish APIs Removed (go-bricks v0.63.0)

```bash
# Symptom: build fails with "c.Publish undefined" / "PublishToExchange undefined"
# / "undefined: messaging.PublishOptions", or a test double stops compiling
# (MockMessagingClient.Publish, MockAMQPClient.PublishToExchange are gone).
# go-bricks v0.63.0 (ADR-096) made the typed publisher the ONLY module-facing
# publish door; the raw-bytes methods left the module-facing types with it.
# Fix: declare a typed publisher and publish values, not bytes.
#   pub := messaging.DeclareTypedPublisher[ProductEvent](decls, opts)  // DeclareMessaging
#   pub.Publish(ctx, client, evt)                                      // service/handler
# Swap the handle in tests behind messaging.EventPublisher[T]
# (messaging/testing.CapturePublisher[T] satisfies it).
# Runtime failure mode: a hand-written AMQPClient or an app.Options
# MessagingClientFactory product carries no byte door, so every publish fails
# with messaging.ErrPublishDoorUnavailable — publish through a framework-built
# client instead.
```

## Sealed Dedup Key Is Typed and Bound to Its Delivery (go-bricks v0.65.0 / v0.66.0)

```bash
# Symptom (compile): cannot use key (variable of struct type messaging.DedupKey)
# as string value. As of go-bricks v0.65.0 (#1630) Metadata.DedupKey() returns,
# and InboxProcessor.ProcessOnce takes, a messaging.DedupKey. Render it with
# key.String(): the persisted gobricks_inbox spelling is unchanged (the wire id,
# or "<sign family>:<jti>" for a sealed key), so no ledger migration.
# messaging.IsSealedDedupKey is gone — use key.Sealed().
# Symptom (runtime, v0.66.0 #1700): a sealed delivery is refused with an error
# wrapping messaging.ErrInvalidEventID —
#   sealed dedup key outside a sealed delivery     (ctx lost the delivery marker)
#   sealed dedup key belongs to another delivery   (a key kept from another delivery)
# — no ledger row is written, the handler's work does not run, and the message
# takes the poison path to the DLQ. The inbox admits a sealed key only under the
# ctx of the delivery that produced it. Rules (payments/module.go follows both):
#   - take the key from THIS delivery's meta.DedupKey(); never cache it
#   - call ProcessOnce with the handler's ctx (or one derived from it), never
#     context.Background() or a detached goroutine
# A replay of the same envelope composes an equal key, so seal-event-demo's
# "same bytes twice" proof is still admitted and then deduplicated by the ledger.
# The payments handler logs dedupKey at INFO on purpose (the framework never
# renders a sealed key itself): it is an identifier, never the PAN or a secret.
```

## JOSE Relay Refuses a Plaintext 2xx (go-bricks v0.65.0)

```bash
# Symptom: POST /api/v1/tokens/relay or /api/v1/tokens/mle-relay fails with an
# error wrapping
#   httpclient: successful response was not JOSE-protected (peer: "...", status: 200)
# and the transport logs one WARN (never the body).
# As of go-bricks v0.65.0 (#1637, ADR-107 amendment) a JOSETransport with an
# Inbound policy refuses a 2xx it did not unwrap: nested mode needs Content-Type
# application/jose; envelope mode (VisaMLEEnvelope) needs a non-empty top-level
# encData member. Non-2xx replies (plaintext error bodies), 204, 304 and HEAD
# still pass through, and the refusal is not retried by WithRetries. Match it
# with errors.Is(err, httpclient.ErrJOSEPlaintextResponse).
# The relays set WithPeerName (#1648), so peer reads "tokens-peer-sim",
# "visa-mle-peer-sim" or (for /tokens/vts-issuer-relay, same rule as nested
# mode) "visa-vts-issuer-peer-sim" — the label their outbound metrics carry.
# The in-process simulators seal every 2xx, so the demo's behavior is unchanged
# — dropping WithRawResponse from the MLE simulator is what would trip it.
# Decision: AllowPlaintextSuccess stays UNSET on every relay; setting it hands
# the caller a body nothing authenticated. A real partner must protect every
# 2xx it answers — fix the partner route, don't set the flag.
```

## AMQP Topology Re-declared on Reconnect (go-bricks v0.65.0)

```bash
# What changed (go-bricks v0.65.0, #1676/#1675, ADR-113): after an AMQP reconnect
# the registry re-runs every exchange/queue/binding declaration once per new
# channel before the consumer re-subscribes, so a broker that lost its topology
# no longer leaves payments.authorized in a silent 404 loop. On success:
#   INFO  Messaging topology redeclared on new channel
# Symptom 1: at reconnect,
#   WARN  Messaging declaration rejected with PRECONDITION_FAILED, skipped until restart ...
# A surviving entity whose arguments no longer match (the classic-vs-quorum DLQ
# pair above, an old unbounded payments.authorized.tap) is skipped for the life
# of the process. Fix the server-side definition and restart. At STARTUP the same
# mismatch still aborts boot.
# Symptom 2: during a broker outage,
#   WARN  Consumer re-subscribe attempt failed, will retry
# from the 5th consecutive failed attempt (attempts 1-4 stay at Debug), with
# amqp_reply_code / amqp_reply_text when the broker refused it. The retry cadence
# is unchanged; the Error Analysis dashboard's log-level panel will show them.
# Not covered: the native streams lane. product-activity (port 5552) is declared
# at startup only, so after a broker wipe the super stream does not come back
# until the app restarts. Fix: once the broker is back, stop `make run` and start
# it again.
```

## `/ready` Key `active_consumers` Renamed (go-bricks v0.65.0)

```bash
# Symptom: a Grafana panel saved in the UI, a New Relic NRQL query or an alert
# reading messaging_stats.active_consumers from GET /api/v1/ready goes flat.
# As of go-bricks v0.65.0 (#1684) that key is gone: it counted tenant consumer
# REGISTRIES, and is now spelled consumer_registries. New beside it:
# declared_consumers, subscribed_consumers, consumer_resubscribes and
# consumer_max_fail_streak.
# As of go-bricks v0.69.0 the whole messaging_stats object has left the /ready
# body (see "/ready Body Is Status Only" below). Read the keys from the debug
# view instead, off by default (DEBUG_ENABLED=true make run, loopback only):
curl -s http://localhost:8080/_sys/health-debug | jq .data.components.messaging.details
# Fix: repoint readers to consumer_registries (the old meaning) or to
# declared_consumers / subscribed_consumers (what the old name suggested), read
# from /_sys/health-debug or from the messaging.consumer.* gauges.
```

## Topology Repair Driven by Publishers (go-bricks v0.67.0)

```bash
# What changed (go-bricks v0.67.0, #1776/#1779, ADR-113 amendment): every pooled
# publisher's new channel now also drives the redeclare pass, not only the
# consumer's. Two visible effects:
# 1. "Messaging topology redeclared on new channel" (INFO) now also appears when
#    the PUBLISHER's channel is replaced: a publish into a deleted exchange, or a
#    dropped publisher connection. It does not appear at the first publish, and
#    usually not at boot: the "" publisher is leased at startup pre-init, before
#    the consumer registry exists, so a first channel that comes up that early
#    finds no topology to replay. It CAN appear once at boot, with
#    channel_generation 1, when that first channel comes up after consumer setup
#    has begun (a slow broker connect); that line is benign. After startup, or
#    with a higher generation, it means a publisher channel was replaced. A
#    publisher the pool creates later (after messaging.publisher.idlettl evicts
#    it) does run one idempotent pass on its first channel.
# 2. An exchange deleted under a live app now heals itself. Before, every later
#    publish to it failed with ErrPublishRetriesExhausted until a restart.
# Caveat, money path: the repair is NOT atomic. The pass runs exchanges, then
# queues, then bindings. Under v0.67.0 a payment that landed after payment-events
# was back but before its queues were re-bound was broker-acked, dropped, and
# answered 202. As of v0.69.0 the payments publisher is Mandatory, so that
# publish is retried for about 0.4s and then answered 500 (see "Payment
# Authorize Returns 500 During a Topology Repair" below). A publish routed to
# payments.authorized before the tap is re-bound still misses the tap. Product
# events (outbox relay, product-events) are not Mandatory and must never be.
# Treat a deleted exchange as an incident and reconcile the payments authorized
# during the repair window.
# See it: make redeclare-demo. Measure the window under load:
# make loadtest-topology-repair ("Lost in repair window" and the payments 5xx are
# reported, not thresholds). See "Topology Self-Repair" in SHOWCASE_PATTERNS.md.
```

## Multi-Tenant Migrate CLI Exit Codes and Summary (go-bricks v0.67.0)

```bash
# Symptom: a script that read any non-zero go-bricks-migrate exit as "a tenant
# failed", or scraped "N tenants total, M failed", misreads the v0.67.0 CLI
# (#1771/#1770, ADR-115). Rebuild the CLI after the pin moves:
make migrate-multitenant-install   # builds Makefile GO_BRICKS_REF (v0.77.0)
# Exit codes: 0 clean; 1 fleet split (something was attempted and something
# failed or was never attempted); 2 nothing attempted, no schema touched (empty
# or failed tenant listing, unreadable tenant store, credential provider that
# could not be built, half-set migrator identity, or any misuse such as an
# unknown flag or a stray argument).
# Every run prints exactly one summary line, even one that stopped early:
#   Migrate summary: verdict=clean, 3 listed, 3 attempted, 0 failed, 0 not attempted
# --json adds verdict / listed / attempted / failed / not_attempted to the
# summary record. make stops on any non-zero exit, so the migrate-multitenant-*
# targets cannot tell 1 from 2 — read the summary line.
make migrate-multitenant-verdict   # all three exit codes side by side, validate only
# Operator rule: NEVER export GOBRICKS_MIGRATE_MIGRATOR_USER or
# GOBRICKS_MIGRATE_MIGRATOR_PASSWORD. One alone makes every run exit 2. Both
# together make one role run every tenant's DDL, which collapses the per-role
# search_path tenant isolation (wiki/MULTI_TENANT_MIGRATION_DEMO.md).
```

## PostgreSQL and Cache Config Refusals (go-bricks v0.65.0 / v0.66.0)

```bash
# None of these fire on this repo's configs (TCP localhost hosts, no
# connectionstring, no cache). They bite when an environment changes that.
# Symptom: startup (or go-bricks-migrate) refuses a database section for:
# - a PostgreSQL connectionstring that carries service= (even an empty one), or
#   names none while PGSERVICE is set (v0.66.0, #1715). A libpq service file
#   would supply host and TLS out of the config's sight; inline its keys instead.
# - TLS claimed on a unix-socket (absolute-path) host: a database.tls block
#   (v0.65.0, #1613), sslmode/ssl* keys in the connectionstring (#1642), or PGSSL*
#   environment variables beside one (v0.66.0, #1699). pgx skips TLS on a socket,
#   so the claim would be dropped silently. Use a TCP host or drop the claim.
# - a connectionstring or host list that names no host, including an empty
#   comma-separated entry (pgx would fall back to an implicit unix socket).
# Cache (v0.66.0, #1740): with cache.enabled and NO cache.redis.keyprefix, every
# key is namespaced under app.name, so the cache re-keys once on upgrade and
# app.name must be a valid key namespace. Decide keyprefix before enabling a
# cache; an explicit "" opts out of the prefix.
```

## Startup Refused for an Empty `SERVER_PROBES_HOST` (go-bricks v0.68.0)

```bash
# Symptom: startup fails with
#   config_invalid: server.probes.host delivered empty — an empty value here falls
#   back to a wider default rather than meaning none ...
# even though server.probes.port is 0 and the probe listener is off.
# go-bricks v0.68.0 (#1802, ADR-120) added an opt-in probe listener:
# server.probes.port (default 0 = off, env SERVER_PROBES_PORT) and
# server.probes.host (unset = server.host, env SERVER_PROBES_HOST). A
# delivered-empty host (SERVER_PROBES_HOST=, `host: ""` or a bare `host:`) is
# refused whatever the port, because falling back to server.host would widen a
# loopback-only bind to every interface. An exported empty variable, or a
# container env entry or Helm value that renders empty, is the usual cause.
# Fix: remove the key or unset the variable to take the default, or give it a
# real address (127.0.0.1 for a sidecar-only probe).
unset SERVER_PROBES_HOST
# The demo sets neither key: the probes stay at /api/v1/health and /api/v1/ready
# on the app listener.
```

## `/ready` Body Is Status Only (go-bricks v0.69.0)

```bash
# Symptom: `curl -s http://localhost:8080/api/v1/ready | jq .messaging_stats`
# prints null. A dashboard, NRQL query or alert that read time, app, a per-kind
# key (database, messaging, streams) or any <kind>_stats object from the /ready
# body goes flat, and a 503 no longer names the blocking kind or carries error.
# As of go-bricks v0.69.0 (#1832, ADR-120) /ready answers exactly
# {"status":"ready"} (200) or {"status":"not ready"} (503). The status codes and
# the rules that decide them are unchanged, so a probe that reads only the code
# needs nothing.
curl -s http://localhost:8080/api/v1/ready        # {"status":"ready"}
# Fix: judge by the status code. Read each kind's status, critical, error and
# counters from /_sys/health-debug (.data.components.<kind>, needs
# DEBUG_ENABLED=true, loopback only), or from the app.readiness.status,
# messaging.consumer.* and messaging.streams.* gauges with the OTLP export on.
# The kind behind a 503 is on the app log:
#   ERROR  Readiness check failed  component=<kind>
# Nothing in this repo reads the body any more: make demo-consumer-readiness
# reads the debug view, and the k6 products-crud setup logs the status only.
```

## Payment Authorize Returns 500 During a Topology Repair (go-bricks v0.69.0)

```bash
# Symptom: POST /api/v1/payments/authorize answers 500 INTERNAL_ERROR, and the
# app logs, for one request:
#   WARN   Message returned by broker as unroutable, retrying...   (up to 4 times)
#   WARN   Publish failed after its last attempt, giving up
#   ERROR  Failed to authorize payment   (error ends "publish returned by broker as unroutable")
# As of go-bricks v0.69.0 (#1835, ADR-122) the payments publisher is Mandatory.
# A publish that no queue bound to payment-events / payment.authorized receives
# is retried on a 100ms backoff within messaging.reconnect.maxpublishattempts
# (default 5, about 0.4s), then fails with ErrPublishRetriesExhausted wrapping
# messaging.ErrPublishUnroutable (match with errors.Is). Before, it was
# broker-acked, dropped, and answered 202.
# Cause 1: a topology repair is running (see "Topology Self-Repair"). Bindings
# are re-declared last; the 500s stop once they are back. If the measured
# redeclare outlasts the budget, raise messaging.reconnect.maxpublishattempts.
# Cause 2: a binding is gone while its exchange is still there. A return does not
# replace the channel, so nothing re-declares it. Check, then restart the app:
docker exec go-bricks-rabbitmq rabbitmqctl list_bindings source_name destination_name routing_key | grep payment-events
# A 500 is unconfirmed, not refused: a deadline, shutdown or lost confirm can
# end in a 500 after the event reached a queue. Reconcile on the orderId in the
# ERROR "Failed to authorize payment" line before re-submitting.
# A caller that retries a 500 mints a new orderId: the endpoint has no
# idempotency key. Metrics side effect for EVERY publish, Mandatory or not: an
# exhausted publish records maxpublishattempts - 1 retries (was
# maxpublishattempts), and the existing retry.reason attribute on
# messaging.client.publish.retries gains the value "returned" (beside
# publish_error | nack | timeout).
```

## Stream Consumer Closed Unexpectedly (go-bricks v0.69.0)

```bash
# Symptom: one ERROR per consumer and per publisher on a lost stream:
#   ERROR  Stream consumer closed unexpectedly and will not reconnect - its stream
#          was likely deleted; it stays down until the service restarts
#   ERROR  Stream publisher closed unexpectedly and will not reconnect - ...
# As of go-bricks v0.69.0 (#1830/#1829, ADR-123) a stream or super stream the
# broker lost under a live app (deleted, or a broker wipe) is reported once at
# ERROR. Nothing is re-declared. The streams kind stays unhealthy on
# /_sys/health-debug until a restart; it is non-critical, so /ready stays 200.
# The activity projection stops moving and each product write logs a WARN for
# its failed activity publish. A single lost super-stream partition can go
# unreported (ADR-123).
# Fix: restart every replica that logged it (stop `make run`, start it again).
# The startup pass re-declares product-activity. A lost consumer skips its
# shutdown offset flush (one WARN), so the restart replays from the last commit,
# which the idempotent projection absorbs. Move any alert keyed on the stream
# client's own "won't be reconnected" line to this ERROR.
```

## Observability Config Refused at Startup (go-bricks v0.75.0)

```bash
# Symptom: startup fails with "observability configuration is invalid".
# Before v0.75.0 the same config logged a WARN ("Failed to initialize
# observability, using no-op provider") and the app ran without telemetry.
# Usual cause: export on without a service name. It is not taken from app.name.
export OBSERVABILITY_ENABLED=true OBSERVABILITY_SERVICE_NAME=go-bricks-demo-project
```

## `/_sys` Answers 403 on Loopback (go-bricks v0.75.0)

```bash
# Symptom: /_sys/job or a debug endpoint answers 403 to a local caller.
# With an empty scheduler.security.cidrallowlist, /_sys/job admits exactly
# 127.0.0.1 and ::1, not the rest of 127.0.0.0/8. A loopback request that carries
# a proxy header (X-Forwarded-*, X-Real-IP, Forwarded, Via) is refused too, with
# the WARN "Loopback grant refused: request carries a relay marker".
# Call it directly, without a local proxy:
curl --noproxy '*' http://127.0.0.1:8080/api/v1/_sys/job
```

## Port Conflicts
```bash
# Stop all services and remove orphaned containers
make docker-down
docker ps -a | grep go-bricks | awk '{print $1}' | xargs docker rm -f
make docker-up
```

## Database Connection Pool Exhaustion
```bash
# Symptom: "no connections available" errors under load
# Solution: Increase pool size in config.development.yaml
database.pool.max.connections: 50  # Increase from default 25
```

## Slow Query Performance
```bash
# Enable slow query logging in config.development.yaml
database.query.slow.threshold: 100ms
database.query.slow.enabled: true

# Run application and check logs for slow queries
make run
```

## Grafana Not Showing Logs
```bash
# Symptom: Loki datasource works but no logs appear in dashboards
# Solution 1: Log export is off by default, also with traces and metrics on. Restart the
# API with the variables in wiki/OBSERVABILITY.md, "Log Collection Architecture"

# Solution 2: Check Grafana Alloy, the local collector, is running and exporting logs
docker logs go-bricks-alloy

# Solution 3: Verify Loki is receiving data
curl http://localhost:3100/ready
curl http://localhost:3100/metrics | grep loki_ingester_streams_created_total

# Solution 4: Ensure application is running and generating logs
docker ps | grep go-bricks

# Solution 5: Test Loki query manually
curl -G -s "http://localhost:3100/loki/api/v1/query" --data-urlencode 'query={service_name="go-bricks-demo-project"}' | jq
```

## Observability Container Health and Image Pins
```bash
# The local-profile collector is Grafana Alloy (go-bricks-alloy). The image ships
# bash but no wget or curl, so its healthcheck sends GET /-/ready over bash's
# /dev/tcp and `docker ps` shows it healthy once every component is up. By hand:
curl -s http://localhost:12345/-/ready        # "Alloy is ready."
docker logs go-bricks-alloy | tail -20
# The New Relic collector image is distroless, so it has no in-container probe.
# Ask its health_check extension from the host instead:
curl -f http://localhost:13133/
# Every observability image is pinned in etc/docker/docker-compose.yml, none on
# :latest. grafana/tempo stays on 2.9.0: Tempo 3.x rejects
# etc/docker/tempo/tempo.yaml ("field ingester not found in type app.Config")
# and exits 1. Bump a pin only together with a config the new version accepts.
```
