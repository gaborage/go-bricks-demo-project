# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

**go-bricks demo project**: the public showcase for the [GoBricks](https://github.com/gaborage/go-bricks) framework. External engineers clone it, run it locally and copy its patterns, so every change should keep that first hour smooth. Modular Go app, PostgreSQL, RabbitMQ (AMQP and native streams), REST over Echo. `cmd/api` is single-tenant; `cmd/tenant-family-demo` is a separate multi-tenant binary.

Read the page that covers what you are changing:

| Page | Covers |
|---|---|
| [wiki/SHOWCASE_PATTERNS.md](wiki/SHOWCASE_PATTERNS.md) | How each capability works here: outbox, streams, JOSE, sealed messages, keystore, readiness, external exchanges, tenant route families |
| [wiki/TROUBLESHOOTING.md](wiki/TROUBLESHOOTING.md) | Startup refusals, retained-volume problems and behavior changes, by symptom |
| [wiki/API_ENDPOINTS.md](wiki/API_ENDPOINTS.md) | Every route, by module |
| [wiki/CODE_TOUR.md](wiki/CODE_TOUR.md) | Where each capability lives; running the app with telemetry on |
| [wiki/OBSERVABILITY.md](wiki/OBSERVABILITY.md) | Local and New Relic stacks, dashboards, queries |
| [wiki/LOAD_TESTING.md](wiki/LOAD_TESTING.md) | k6 scenarios and tuning keys |
| [wiki/DEPLOYING.md](wiki/DEPLOYING.md) | Environment variables outside development |

## Delegating to subagents

Subagents multiply cost and time: each one re-establishes context, re-explores, and reports back, and you then re-read its report. Delegate rarely and only when the payoff clearly exceeds that overhead.

Do use subagents for large tasks that are genuinely independent and parallelizable, such as a wide investigation across several modules.

Do NOT use subagents for:
- Work you could finish yourself in a handful of tool calls: a few file reads, a handful of edits, a simple search, a test run.
- Review, verification, or double-checking your own work. Verification belongs in the main loop.

When you do delegate:
- If one subagent can complete the task, use one. Launch independent agents in a single message so they run concurrently.
- Use `model: "sonnet"` for mechanical, low-stakes work and `model: "opus"` for work that needs judgment.
- Give file paths, constraints, the relevant rules from this file and a definition of done (tests to run) up front.
- Never re-read files an agent already summarized; trust the report, spot-check only what you'll edit.

Read only the line ranges you need from large files. Don't echo file contents or long diffs back to the user; report conclusions.

## Commands

```bash
make dev            # docker-up + all migrations + generate-keys (replaces the keys in certs/)
make run            # Build and run; needs the services, migrations and certs/ in place
make check          # fmt + lint + test: run before pushing
make test           # All tests with the race detector
make migrate        # Flyway, main database (migrate-analytics for the second one)
make docker-down    # Stops everything AND deletes the volumes
go test -run TestProductServiceRecordsActivityOnCreate ./...   # One test
```

`make help` lists the rest, including the `*-demo` targets that prove each capability. Load tests need k6 (`make loadtest-install`); start with `make loadtest-smoke`. `make loadtest-topology-repair` deletes both AMQP exchanges.

## Architecture

- **Bootstrap:** [cmd/api/main.go](cmd/api/main.go) calls `app.NewWithOptions(newAppOptions())`, registers `getModulesToLoad()` in order and calls `Run()`. Startup failures are fatal on purpose.
- **Module layout:** `internal/modules/<name>/` holds `module.go` (wiring), `domain/`, `repository/`, `service/` and `handlers/`. [products](internal/modules/products/) is the reference.
- **Module contract:** `app.Module` is `Name()`, `Init(*app.ModuleDeps) error` and `Shutdown() error`. Routes (`app.RouteRegisterer`), AMQP (`app.MessagingDeclarer`) and jobs (`app.JobProvider`) are optional interfaces. A drifted `DeclareMessaging` name or signature is a silent no-op, so pin it with `var _ app.MessagingDeclarer = (*Module)(nil)`.
- **Dependencies:** store the accessor functions `deps.DB`, `deps.DBByName` and `deps.Messaging` in `Init` and call them with the request's `ctx`, which selects the tenant. Wire repository, then service, then handler.
- **New module:** create the directories, implement the interfaces, and add an entry to `getModulesToLoad()`.

### Registration order

- `keystore` before any module with `jose:`-tagged routes.
- `keystore` and `inbox` before `payments`.

### Configuration

- [config.yml](config.yml) loads in every environment and stays environment-neutral: no hosts, credentials or key paths. [config.development.yaml](config.development.yaml) is the development overlay. Environment variables override both.
- Never add a `config.yaml`: go-bricks would load it instead of `config.yml`.
- `app.debug: true` in the overlay is what keeps `error.details` in development responses.

### Framework dependency

`go.mod` pins the go-bricks main commit `04aec1db`, a candidate for v0.77.0. The CLI commands in the Makefile and README stay on the v0.75.0 tag until it is released. Decisions for each upgrade are in `wiki/GOBRICKS_V*_UPGRADE.md`.

- Bump with `go get github.com/gaborage/go-bricks@<commit-or-tag>`. Never commit a `replace` directive.
- To build against a sibling checkout, use `go work init . ../go-bricks`. `go.work` must stay untracked, because CI and clean clones have no such checkout. `GOWORK=off` returns to the pin.

## Code conventions

- Use what the framework ships before writing plumbing. Prefer explicit, type-safe code and small interfaces. Add only what the showcase demonstrates today.
- Pass `context.Context` first everywhere. No globals for tenant or trace ids.
- Log with `deps.Logger` and structured fields. Return go-bricks structured errors from handlers.
- Test repository queries, handlers, consumers and service logic: happy path plus critical errors, 60-70% coverage of business logic. Each capability needs one runnable example.
- Migrations are Flyway files in [migrations/](migrations/): `V<N>__description.sql`.

### Queries

Use the query builder and its Filter API, and finish with `ToSQL()`:

```go
qb := database.NewQueryBuilder(database.PostgreSQL)
f := qb.Filter()
query, args, err := qb.Select("id", "name").From("products").Where(f.Eq("id", id)).ToSQL()
```

Identifier arguments take plain or qualified names only. An expression compiles, then fails at `ToSQL()`, so exercise the endpoint. `cols.As(alias)` is the exception: it panics on a bad alias. Put expressions in `qb.MustExpr`, which does not escape anything:

```go
// SECURITY: Manual SQL review completed - constant aggregate, no caller input
qb.Select(qb.MustExpr("COUNT(*)"))
```

### Security

- Validate input at every boundary: HTTP handlers, message consumers, queries.
- Every raw-SQL call site needs a `// SECURITY: Manual SQL review completed - <what was verified>` comment: `f.Raw`, `jf.Raw`, `database.Raw`, a string `Having(...)`, `qb.Expr`, `qb.MustExpr`, and any other method that takes SQL text. The compiler does not enforce it; review does. Never interpolate user input into them.
- Secrets come from environment variables or a secret manager. Never commit them, and never put them in logs or error messages.
- Never log a PAN. A type that holds card data implements `logger.Redactor` with a value receiver, and its output keys must not contain `pan`.
- Audit-log sensitive operations with trace ids.

## Traps

Most of these stay green in `go build`. Details are in [wiki/SHOWCASE_PATTERNS.md](wiki/SHOWCASE_PATTERNS.md).

**Routes**
- A simulator route sits under `/__sim/` **and** carries `server.WithTags("simulator")`; startup refuses one without the other. Development-only simulators are guarded inside their module.
- Key dashboards and alerts on `http.route`. `url.path` prints parameters as `REDACTED`.
- Point liveness probes at `/health`, never `/ready`, or a broker incident becomes a restart loop.

**Database**
- The demo owns the outbox DDL (`outbox.autocreatetable: false`), so run `make migrate` before `make run`.
- An advisory lock, its work and its unlock share one `db.Session`. Through the pool, the unlock can release nothing and still succeed.

**AMQP**
- All modules share one declaration set. Never declare `partner-events`: another service owns it, and `partnerfeed` only references it.
- `product-events` has no bound queue, so its publishes must never be `Mandatory`. The payments publisher must stay `Mandatory`.
- A module with a `seal:`-tagged type must join payments outside the validated set in [cmd/api/messaging_declarations_test.go](cmd/api/messaging_declarations_test.go).

**Streams**
- Consumers must be idempotent and goroutine-safe: delivery is at-least-once and concurrent across partitions.
- Declare one publisher per target per process. A second one panics at startup.
- Never edit the partition count of an existing super stream: the change is silently ignored. Declare a new one.
- `product-activity` is declared only at startup, so a lost stream needs an app restart.

**JOSE and sealed messages**
- Tag both request and response with `jose:`, or startup panics.
- Set `SigAlg: josev4.PS256` explicitly on the VTS Issuer policies; the default is RS256 and only the partner would reject it.
- Leave `AllowPlaintextSuccess` unset: it returns a body nothing authenticated.
- `seal:`-tagged types ride the classic typed AMQP lane only, never streams, and `outbox.Publish` takes them only as `publisher.Seal` bytes.
- Take the dedup key from this delivery's `meta.DedupKey()` and call `ProcessOnce` with the handler's `ctx`. Otherwise the message is refused and dead-lettered.
- `seal:` tags name a key family; the keystore holds its generations (`payments.sign.v1`). Renaming a kid also touches [scripts/seal-payload.sh](scripts/seal-payload.sh).
- Never run `open-event` with `-print-subject` (it prints the PAN), and install it rather than `go run` it, which hides its exit codes.

**Multi-tenant migrations**
- Never export `GOBRICKS_MIGRATE_MIGRATOR_USER` or `GOBRICKS_MIGRATE_MIGRATOR_PASSWORD`. Together they make one role run every tenant's DDL, which breaks tenant isolation.

## Contributing

- `make check` must pass before pushing. CI runs golangci-lint, tests with the race detector, a build, and govulncheck.
- When a change adds a capability, config key or environment variable, update what applies: [README.md](README.md), `.env.example`, the config files, the matching wiki page, and this file only for a rule that every session needs.
- Record framework-impacting and breaking decisions in [wiki/](wiki/).
