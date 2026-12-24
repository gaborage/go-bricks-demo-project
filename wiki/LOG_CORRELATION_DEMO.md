# Log Correlation Demo

`make log-correlation-demo` checks five go-bricks logging behaviors against a
running instance of this app. They come with go-bricks v0.73.0
and v0.75.0 (C75.24) and need no configuration:

| Atom | Behavior |
|------|----------|
| C73.29 (ADR-167) | The access line's `url.path` and message, the span's `url.path` and every framework WARN/ERROR `path` print the matched route template with each parameter as `REDACTED`. `http.route` keeps the raw template. An unmatched request prints the bare `REDACTED`. |
| C73.30–C73.32 | `Panic recovered`, `unhandled error`, `[server.tenant]`, `[server.ip_preguard]` and the forwarded-client-cert WARNs carry `http.route`, `request_id`, `correlation_id` (the same value) and, under a valid span, `trace_id`/`span_id`. |
| C73.33 | A WARN/ERROR logged through the request context, or `HandlerContext.EscalateSeverity`, keeps the access line and raises it to `level=warn result_code=WARN` (or error). |
| C73.37 | The access line records the status the client received when a handler panics or returns an error: a panic is `500`, `level=error`, `result_code=ERROR`. |
| C75.24 (ADR-190) | A line the app writes through `logger.WithContext` carries the request's `correlation_id` and `action_id`, the same values as its access line. |

## Run it

```bash
make docker-up && make migrate   # postgres + broker
make generate-keys               # first time only
make log-correlation-demo        # builds, boots its own instance on :18090
```

The script refuses a port that is already in use. `make run` on :8080 can stay
up. Set `APP_PORT` to move the instance, and `LOG_DIR` to keep its log in a
fixed place. The log is kept after the run, and its path is printed in the verdict.

## What it sends and checks

| Request | Checks |
|---------|--------|
| (startup) | one INFO `[server.paths] inbound paths render from the matched route template rule=masked_route_template listener=application token=REDACTED unmatched=REDACTED` |
| `GET /api/v1/legacy/products/<random uuid>` | 404; access line `url.path=/api/v1/legacy/products/REDACTED`, `http.route=/api/v1/legacy/products/:id`, message `GET /api/v1/legacy/products/REDACTED completed in …` |
| `GET /api/v1/no-such-route/<random uuid>` | 404; access line `url.path=REDACTED` |
| `GET /api/v1/__sim/observability/warn/<token>` | 200; the handler's WARN carries the access line's `correlation_id` and `action_id`; access line `level=warn result_code=WARN`, status 200, masked `url.path` |
| `GET /api/v1/__sim/observability/escalate/<token>` | 200; access line `level=warn result_code=WARN` |
| `GET /api/v1/__sim/observability/panic/<token>` | 500; `Panic recovered` with `http.route=/api/v1/__sim/observability/panic/:token` and `request_id` = `correlation_id` = the response's `X-Request-ID`; access line status 500 at `level=error result_code=ERROR` |
| `POST /api/v1/tokens` with `Content-Type: application/json` | 415; access line status 415 at `level=warn result_code=WARN`; the `jose: operation failed` ERROR carries `http.route` and `correlation_id` without raising the access line to error |
| (whole log) | none of the ids or tokens sent in a path appears in any line |

The `/__sim/observability` routes belong to the logproof module
([internal/modules/logproof/](../internal/modules/logproof/)) and are
registered only when two guards pass: the opt-in
`custom.logproof.enabled` (env `CUSTOM_LOGPROOF_ENABLED=true`, off by default)
and `APP_ENV=development`. One of them panics on purpose, and development is the
framework default and the Dockerfile's `APP_ENV`, so the environment alone is not
enough. The script sets both for its own instance; `make run` registers none of
them. The cmd/api route policy requires their `"simulator"` tag.

Each request is matched to its lines by the response's `X-Request-ID`, which
the access line carries as both `request_id` and `correlation_id`. A line the app
writes through `logger.WithContext` has only `correlation_id`, so join app lines on
that key.

## Reading the output

```
── 3/5  Panic recovered correlation (C73.31, C73.37) ──
PASS  panic route answers 500
PASS  Panic recovered http.route is the template
PASS  Panic recovered correlation_id = X-Request-ID
PASS  panic access line status 500 (C73.37)
```

One panicking request writes three ERROR lines: the access line, whose `error`
field holds the recovered error, `Panic recovered` and `unhandled error`. They
share one `request_id`, so count requests on the access line.

`trace_id`/`span_id` are not checked: `config.development.yaml` leaves the OTLP
export off, so no request has a valid span context. Boot with the
`OBSERVABILITY_*` variables from the [runtime tour](CODE_TOUR.md#runtime-tour-15-20-minutes) to see them.

## Repointing log queries

A query keyed on a concrete path finds nothing after the bump. Key it on the
template instead:

```logql
# before: one product's requests by its concrete id, now matches nothing
{container_name=~".*"} | json | url_path="/api/v1/products/0b9a6f0e-1c2d-4e5f-8a9b-0c1d2e3f4a5b"

# after: one series per route
{container_name=~".*"} | json | http_route="/api/v1/products/:id"
```

Loki's `json` stage turns `http.route` into `http_route`. Nothing in this
repository's Grafana dashboards or k6 scripts reads `url.path`. A concrete path
needed for an incident lives at the edge (load balancer or WAF logs).
