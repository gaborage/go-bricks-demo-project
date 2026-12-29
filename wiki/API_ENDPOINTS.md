# API Endpoints

Base path: `/api/v1` (configured in `config.yml: server.path.base`)

**Health checks:**
- `GET /api/v1/health` - Liveness probe
- `GET /api/v1/ready` - Readiness probe (checks DB + messaging)
- `GET /_sys/health-debug` - Per-component readiness detail, including the consumer arm (framework debug endpoint at the URL root, off by default and loopback-only; `make demo-consumer-readiness` enables it for the app it boots)

**Scheduler system endpoints** (framework; while `scheduler.security.cidrallowlist` is empty, only `127.0.0.1` and `::1` are admitted, and only without a proxy header such as `X-Forwarded-For` or `Via`):
- `GET /api/v1/_sys/job` - List the registered jobs (the products report job is `test-job`)
- `POST /api/v1/_sys/job/:jobId` - Trigger a job now (202 Accepted); `make advisory-lock-demo` fires `test-job` on two replicas at once

**Products module:**
- `GET /api/v1/products?page=1&pageSize=10` - List products (paginated; `page` and `pageSize` are required, a bare call answers 400)
- `GET /api/v1/products/:id` - Get product by ID
- `POST /api/v1/products` - Create product
- `PUT /api/v1/products/:id` - Update product
- `DELETE /api/v1/products/:id` - Delete product

**Legacy module** (raw response, no APIResponse envelope):
- `GET /api/v1/legacy/products?page=1&pageSize=10` - List products (raw JSON; same required pagination)
- `GET /api/v1/legacy/products/:id` - Get product by ID (raw JSON)

**Webhooks module** (KeyStore signing demo):
- `POST /api/v1/webhooks/sign` - Sign a JSON payload with RSA key
- `POST /api/v1/webhooks/verify` - Verify a payload's signature

**Tokens module** (JOSE middleware demo — VTS-style):
- `POST /api/v1/tokens` - JOSE-protected partner endpoint (decrypt+verify in, sign+encrypt out)
- `POST /api/v1/tokens/relay` - Plaintext entry that drives the outbound `JOSETransport` against the peer simulator
- `POST /api/v1/__sim/peer/tokens` - In-process peer simulator (inverse JOSE policy; demo-only)
- `POST /api/v1/tokens/mle-relay` - Plaintext entry that drives the outbound bare-JWE + Visa MLE envelope transport against the MLE peer simulator
- `POST /api/v1/__sim/peer/mle` - In-process MLE peer simulator (bare-JWE, manual `jose.Open`; demo-only)
- `POST /api/v1/tokens/vts-issuer-relay` - Plaintext entry that drives the outbound JWS-of-JWE (VTS Issuer) transport; its peer simulator is the relay client's in-process base transport, so it has no `/__sim/` route

**Payments module** (sealed AMQP messages demo):
- `POST /api/v1/payments/authorize` - Authorize a payment; publishes a sealed `payment.authorized` event (202 Accepted; the response carries `cardLast4`, never the PAN)

**Activity module** (RabbitMQ super-stream demo):
- `GET /api/v1/products/activity` - Projection built by the stream consumer: per-product event counts, per-partition delivery counts, a ring of the last 50 events (each carrying the `product-activity-N` partition it arrived on), and `publisherReady` — the v0.64.0 `streams.Publisher.Ready()` snapshot for the module's publisher handle
- `POST /api/v1/__sim/streams/poison` - Publishes malformed bytes through the same publisher handle so they land on a partition; the typed consumer skips them and keeps going (demo-only, like the tokens peer simulator)

**Analytics module** (named-database demo — stores views in the `analytics` database via `deps.DBByName`):
- `POST /api/v1/analytics/views` - Record a product view (`{"productId": ...}` plus optional user agent, IP, session and referrer)
- `GET /api/v1/analytics/views/:productId` - View stats for one product (total, today, this week, last viewed)
- `GET /api/v1/analytics/views` - Most-viewed products (`?limit=`)

**Alerts module** (WebSocket demo):
- `GET /api/v1/devices/:deviceId/live` - WebSocket. Refused before the upgrade with 403 (unknown device, or a page from another origin), 429 or 503 (connection limits). Server messages: `alert`, `acked`, `error`, `bye`; device messages: `{"type":"ack","id":1}`, `{"type":"bye"}`
- `POST /api/v1/devices/:deviceId/alerts` - Queue an alert (201; 404 for an unknown device). `phone-1` and `phone-2` are seeded, and `demo-script` for `make live-alerts-demo`
- `GET /api/v1/phone` - Phone-like test page, with `/phone/phone.js` and `/phone/phone.css` (development only)

**Partner feed module** (external exchange demo, off by default):
- No HTTP routes. Its only surface is a typed consumer on `partnerfeed.stock.updated`, bound to `partner-events` — an exchange another service owns. See [External Exchanges](SHOWCASE_PATTERNS.md#external-exchanges-consuming-from-an-exchange-another-service-owns).

**Logproof module** (masked paths and correlated framework lines, off by default — registered only with `CUSTOM_LOGPROOF_ENABLED=true` in a development environment):
- `GET /api/v1/__sim/observability/warn/:token` - Logs one WARN through the request context, answers 200; the access line is written at `level=warn result_code=WARN`
- `GET /api/v1/__sim/observability/escalate/:token` - Calls `HandlerContext.EscalateSeverity(zerolog.WarnLevel)`, logs nothing, answers 200; same escalated access line
- `GET /api/v1/__sim/observability/panic/:token` - Panics with a constant value; the framework answers 500 and logs `Panic recovered` with `http.route`, `request_id` and `correlation_id`; the access line records 500 at `level=error result_code=ERROR`

**Partner portal module** (multi-tenant only — served by `cmd/tenant-family-demo` on :18091, never by `cmd/api`; see [Tenant-Owned Route Families](SHOWCASE_PATTERNS.md#tenant-owned-route-families-separate-multi-tenant-binary)):
- `GET /api/v1/partner/v2/whoami` - Tenant-owned family route (development only): bearer JWT required, tenant from its `tenant` claim; 401/403 bodyless faults
- `GET /api/v1/tenants/whoami` - Behind the tenant seat; tenant from `X-Tenant-ID` (grammar checked, existence not)
- `GET /api/v1/t/:tenant/whoami` - Behind the tenant seat; tenant from the path, written only when the store holds it, else 400
- `POST /api/v1/__sim/partner-token` - Mints a JWT for the family with the in-process issuer (demo-only, development only, needs `X-Tenant-ID`)
