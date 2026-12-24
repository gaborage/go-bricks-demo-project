# go-bricks main `0eb5f27f` → v0.75.0: operator decision record

This record covers the move from the v0.73.0 candidate commit `0eb5f27f` to the
v0.75.0 tag. The changes are the atoms in the framework's migration guide
(`wiki/migrations.md`): C73.37 to C73.42, C74.1 to C74.19 and C75.1 to C75.30, 55
in total. Every one was judged against this repository; those not named below do
not reach it. The previous record is
[GOBRICKS_V073_UPGRADE.md](GOBRICKS_V073_UPGRADE.md).

## At a glance

- **No compile break, no schema migration, no change to a config file.** The bump
  built and passed every test before any source edit.
- **Startup is stricter.** A malformed broker or stream URL and an invalid
  observability config now stop the app.
- **Logs say more.** A panic's access line records the 500, each consumed message
  writes one action record, and context-bound lines carry the request's ids.
- **One feature adopted:** the framework's correlation ids replace a hand-copied
  request id in the logproof module.

## Version path

| Hop | Atoms | What reaches the demo |
|-----|-------|-----------------------|
| `0eb5f27f` → v0.73.0 | C73.37–C73.42 | C73.37; C73.39 needed a decision |
| v0.73.0 → v0.74.0 | C74.1–C74.19 | No repo change; startup URL checks for operators |
| v0.74.0 → v0.75.0 | C75.1–C75.30 | C75.12, C75.16, C75.18, C75.19, C75.24, C75.28, C75.30 |

Direct requirements that move with it: `pgx/v5` 5.12.0 → 5.13.0 and `echo/v5`
5.4.4 → 5.4.7. Indirect: OpenTelemetry Go 1.47.0 → 1.48.0, `amqp091-go` 1.16.0 →
1.17.0, `rabbitmq-stream-go-client` 1.9.0 → 1.10.1.

## Changes the compiler catches

None reaches this repository.

## Config and runtime decisions

- **C73.37, a panic's access line records 500/ERROR.** The logproof test and
  `make log-correlation-demo` left the old, wrong 200/INFO unasserted. They now
  assert status 500, `error` and `ERROR`.
- **C73.39, a family's tenant must exist.** The framework now refuses an unheld
  tenant claim itself, with a bodyless 400. **Decision: keep `heldTenantClaim` in
  partnerportal.** It runs first and keeps the documented 403 and the two unit
  tests behind it; the framework's check is the backstop.
- **C74.2, C74.3, broker and stream URLs.** One that does not parse, or carries a
  raw `@` after the host, fails startup. The development URLs pass.
- **C74.11, a key resolver fault gets its own code.** Not reachable here: the
  keystore resolver reports every lookup failure as an unknown kid.
- **C74.15, pgx no longer re-runs a statement after the connection dropped.** The
  only SQL write on the payments path is the inbox insert, which runs in a
  transaction and was never re-run. No change.
- **C75.9, C75.11, telemetry timeouts.** Not set in this repository. See the
  operator section.
- **C75.12, an invalid observability config fails startup.** It used to log a WARN
  and run without telemetry. `observability.enabled: true` alone is invalid:
  `observability.service.name` is required.
- **C75.16, JOSE and sealed compacts must be canonical base64url.** Every producer
  here uses the framework's encoder. Changing a segment's last character can now
  answer `NOT_SEALED` instead of `SEAL_SIGNATURE_INVALID`.
- **C75.18, C75.19, `/_sys/job` on loopback.** With an empty allowlist only
  `127.0.0.1` and `::1` are admitted, without proxy headers. The demo scripts call
  `127.0.0.1` directly. **Decision: keep the allowlist empty.**
- **C75.28, C75.30, more exported log records.** With log export on, each
  `payments.authorized` message adds one action record, and the database, messaging
  and cache managers log through the export too.

`rabbitmq-stream-go-client` 1.10.1 has no atom but reworks the producer queue. The
`product-activity` round trip was checked against a real broker. Treat it as a
variable when comparing performance runs.

## Features

- **Adopted, C75.24:** `logger.WithContext` writes `correlation_id` and `action_id`.
  The logproof WARN handler no longer copies `X-Request-ID` by hand, and its test
  and demo script join on `correlation_id`.
- **Skipped, nothing hand-written to replace:** `ForUpdateSkipLocked`,
  `messaging.DeathCount`, `config.ValidateResolver`, the PostgreSQL test container
  settings, the OTLP attempt timeouts.
- **Recommended, not adopted (new security controls):** the separate `/_sys`
  listener (`server.sys.port`) for deployed environments, and
  `OpenedDocument.Wipe` for a consumer that opens sealed documents itself.

## Per-environment operator config changes required before deploy

### Development (`make run`, demo scripts, `cmd/tenant-family-demo`)

None. Reinstall the migration CLI with `make migrate-multitenant-install`.

### Any deployed environment

1. Check `MESSAGING_BROKER_URL` and `MESSAGING_STREAMS_URI`: percent-encode
   reserved characters in the password and vhost. A bad value stops startup.
2. With `OBSERVABILITY_ENABLED=true`, set `OBSERVABILITY_SERVICE_NAME`. If the
   current pod logs `Failed to initialize observability, using no-op provider` with
   an error starting `invalid observability config:`, the next deploy will not start
   until that config is fixed. Other errors on that line, such as a failed exporter
   setup, still only disable telemetry.
3. With gRPC export and `OBSERVABILITY_ENVIRONMENT` set to anything but
   `development`, set `OBSERVABILITY_TRACE_EXPORT_TIMEOUT=10s` and
   `OBSERVABILITY_METRICS_EXPORT_TIMEOUT=10s` to keep the old bound. Unset, an
   export to a dead collector now blocks for up to 60s.
4. Remove `OTEL_EXPORTER_OTLP_*TIMEOUT`, `OTEL_GO_X_CARDINALITY_LIMIT` and an empty
   or invalid `PGSSLCERTMODE`, if set.
5. Write CIDR entries in `SCHEDULER_SECURITY_CIDRALLOWLIST`,
   `SCHEDULER_SECURITY_TRUSTEDPROXIES` and `DEBUG_TRUSTEDPROXIES` without host bits
   (`10.0.0.0/24`, not `10.0.0.5/24`). One with host bits stops startup.
6. Keep `DATABASE_QUERY_LOG_PARAMETERS` off: with log export on, bind values would
   reach the log backend.
7. Re-point queries: outbound client spans carry no `url.path`; `runtime.go.*`
   metrics are gone; `log.type=action` also counts consumed messages. Expect more
   5xx and ERROR access lines, because panics were recorded as 200 before.

## Known gap, not caused by this upgrade

The `pan` entry in `log.sensitivefields` also matches `span_id`, so framework lines
such as `Panic recovered` print `span_id` as `***`. The filter code is the same at
the old pin. Join on `trace_id` or `request_id`.
