# go-bricks v0.75.0 → v0.77.0: operator decision record

This record covers the move from the v0.75.0 tag to the v0.77.0 tag, by way of the main
commit `04aec1db`. The changes are the atoms C76.1 to C76.10 and C77.1 to C77.9 in the
framework's migration guide (`wiki/migrations.md`), judged against this repository. The
previous record is [GOBRICKS_V075_UPGRADE.md](GOBRICKS_V075_UPGRADE.md).

## At a glance

- **No compile break, no config change.** The bump built and passed every test before
  any source edit.
- **One feature adopted:** WebSocket routes (ADR-203), in the alerts module. It brings
  one schema migration, `V5__create_device_alerts.sql`: run `make migrate`.
- **A new reserved config section:** `websocket`. Nothing here sets it, so the framework
  defaults apply (5,000 connections per replica, 64 KiB messages, a ping every 30s).

`pgx/v5` moves from 5.13.0 to 5.14.1, which fixes four advisories (C77.8).
`echo/v5` moves from 5.4.7 to 5.5.0 and `mapstructure/v2` from 2.5.0 to 2.6.0.
`coder/websocket` becomes a direct requirement, for the dummy phone only: the module
itself uses the framework's `websocket` package.

## Decisions

- **C76.3, a job's log lines share its run's correlation id.** The products report job
  gains it without a change.
- **C76.4 and C76.5, compile breaks.** Every `app.OutboxEvent` literal here is keyed,
  and nothing implements `BuildUpsert`.
- **C76.8, a nil or empty filter is refused.** Every `Where` here gets a built filter.
- **C76.9, a consumer channel that closes at once re-opens after a backoff.** No change.
- **C77.5, sealed JOSE failures and `traceparent`.** On the tokens routes, a verified
  request now gets a sealed 500 after a panic, and sealed responses carry `traceparent`.
  No change here.
- **C77.9, the `websocket` config section.** Adopted with the alerts module; see above.
- **C77.1, C77.2 and C77.8 depend on the environment.** Nothing here sets `PGSERVICE`,
  `connectionstring` or `sslmode=verify-ca`. Check them where a deployment does.
- **C76.1, C76.2, C76.6, C76.7, C76.10, C77.3, C77.4, C77.6, C77.7** do not reach this
  repository.

## CLI versions

`GO_BRICKS_REF`, the migration CLI's version, is on v0.77.0, like `go.mod` and the
`seal-event` and `open-event` commands in the README. To rebuild an
installed CLI, run `make migrate-multitenant-install`. With `GO_BRICKS_PATH` set, that
target builds whatever the checkout there holds, so unset it or check out v0.77.0 in it
first.
