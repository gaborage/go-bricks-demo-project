# Showcase Patterns

How each go-bricks capability is used in this demo, what to watch for, and the command that proves it.

- [Database Session Timezone (v0.29.0+)](#database-session-timezone-v0290)
- [Cross-Module Messaging Validation](#cross-module-messaging-validation)
- [Raw Response Mode](#raw-response-mode)
- [Simulator Route Policy (startup veto)](#simulator-route-policy-startup-veto)
- [Transactional Outbox Pattern](#transactional-outbox-pattern)
- [Scheduled Job Under an Advisory Lock (Database Session)](#scheduled-job-under-an-advisory-lock-database-session)
- [KeyStore RSA Signing](#keystore-rsa-signing)
- [JOSE Middleware (Nested JWE-of-JWS)](#jose-middleware-nested-jwe-of-jws)
- [Sealed Messages (JWE-of-JWS on AMQP)](#sealed-messages-jwe-of-jws-on-amqp)
- [Topology Self-Repair (exchange loss, go-bricks v0.67.0 / v0.69.0)](#topology-self-repair-exchange-loss-go-bricks-v0670--v0690)
- [Streams & Super-Streams (native RabbitMQ stream protocol)](#streams--super-streams-native-rabbitmq-stream-protocol)
- [Consumer-Aware Readiness (`messaging.consumers.critical`)](#consumer-aware-readiness-messagingconsumerscritical)
- [External Exchanges (consuming from an exchange another service owns)](#external-exchanges-consuming-from-an-exchange-another-service-owns)
- [Masked Paths and Correlated Framework Lines (go-bricks v0.73.0)](#masked-paths-and-correlated-framework-lines-go-bricks-v0730)
- [WebSocket Routes (live alerts)](#websocket-routes-live-alerts)
- [Tenant-Owned Route Families (separate multi-tenant binary)](#tenant-owned-route-families-separate-multi-tenant-binary)

## Database Session Timezone (v0.29.0+)

Every new database connection has its session timezone set to a configured IANA name. **Breaking behavior change** in go-bricks v0.29.0: apps that previously inherited the database server's default now default to UTC. Set `database.timezone: "-"` to preserve the legacy behavior — keep the quotes in YAML so the hyphen doesn't get parsed as a list marker.

The framework applies the setting per *physical* connection (PostgreSQL via pgx `RuntimeParams` in the StartupMessage), so pool members spawned later for growth or after drops don't drift back to the server default — a real bug a one-shot `SET TIME ZONE` after `sql.Open` would have.

Demo config in [config.yml](../config.yml) — default DB uses `UTC`, the `analytics` named DB uses `Asia/Tokyo` to make the per-DB enforcement visible.

The setting belongs to the app's connections, not to the server, so a plain `psql` session shows the server's own default. `PGTZ` makes `psql` send the timezone when it connects, as the framework does:

```bash
psql -h localhost -p 5433 -U postgres -d analytics -c "SHOW TIMEZONE;"                  # → the server default
PGTZ=Asia/Tokyo psql -h localhost -p 5433 -U postgres -d analytics -c "SHOW TIMEZONE;"  # → Asia/Tokyo, as the app sees it
```

See [ADR-016](https://github.com/gaborage/go-bricks/blob/main/wiki/adr_016_database_session_timezone.md) for the full rationale (incl. Oracle implementation, accepted values, rejected alternatives).

## Cross-Module Messaging Validation

[cmd/api/messaging_declarations_test.go](../cmd/api/messaging_declarations_test.go) walks `getModulesToLoad()` and, for every enabled module that declares messaging, runs `Init` and `DeclareMessaging` into **one** `messaging.Declarations`, as `app.Run()` does, then asserts `Validate()` passes. Payments is the one exception, as the first bullet below explains. Some refusals concern the whole set rather than one call site: two modules declaring one name with shapes that cannot merge (go-bricks v0.66.0, #1736), or a local exchange of a type the broker does not know (#1712). `go build` and each module's own tests stay green on those, so without this test they surface only at `make run`.

- **Payments is validated apart, at the sealing seam.** Its seal-tagged publisher and consumer resolve their key generations against a sealing runtime that only `app.Run()` can configure since go-bricks C72.9 (ADR-139). Outside an App, `Validate()` reports that runtime's not-configured error before any topology rule. So the pass and the defect tests run on the set without payments, and a third test asserts that the full set stops at exactly that error, which also proves the `messaging/sealed` codec is linked. A fourth test declares payments alone and asserts that none of its exchange or queue names appears in the other modules' set, so a name conflict with another module still fails CI. Payments' dead-letter routing (C72.13), its publisher destinations and its key resolution are now proven only by a real boot.
- **Framework modules are skipped, as the framework skips them.** Scheduler, outbox, inbox and keystore declare no messaging at the pinned go-bricks, and their `Init` needs a validated config, a database or DER files.
- **A companion test adds one defect of each kind to the demo's own set** and asserts `Validate()` refuses it, so the pass cannot come from a validator that accepts anything.
- **New modules are covered automatically.** A module that declares messaging is exercised as soon as it is in `getModulesToLoad()`. One with a seal-tagged type fails the pass until it joins payments outside the validated set.

## Raw Response Mode

Use `server.WithRawResponse()` to bypass the standard `APIResponse` envelope (`{"data": ..., "meta": {...}}`). This is designed for the **Strangler Fig migration pattern**: incrementally replacing legacy APIs while maintaining backward compatibility with existing consumers.

```go
// Standard route — response wrapped in APIResponse envelope
server.GET(hr, r, "/products/:id", h.GetProduct)
// → {"data": {"id": "...", "name": "..."}, "meta": {"timestamp": "...", "traceId": "..."}}

// Raw response route — handler return value sent directly as JSON
server.GET(hr, r, "/legacy/products/:id", h.GetProduct,
    server.WithRawResponse(),
    server.WithTags("legacy"),
)
// → {"id": "...", "name": "..."}
```

The handler signature is identical — only the route option changes the wire format. See [internal/modules/legacy/](../internal/modules/legacy/) for a complete example.

## Simulator Route Policy (startup veto)

[cmd/api/main.go](../cmd/api/main.go) boots with `app.NewWithOptions(newAppOptions())`, and its only override is `PostRegisterRoutes` (go-bricks v0.65.0, #1672). `app.New()` is `app.NewWithOptions(nil)`, so config loading and every dependency stay as they were. The framework calls the hook once per `Run` with every registered route: module routes, the `/_sys/` debug endpoints and the health/ready probes. The call comes after the framework's duplicate-route check and before the listener opens, and a non-nil error aborts startup.

The demo's hook, [internal/routepolicy/policy.go](../internal/routepolicy/policy.go), installed by [cmd/api/route_policy.go](../cmd/api/route_policy.go), enforces one marking rule in both directions: a route with a `__sim` path segment carries the `"simulator"` tag, and a route with that tag sits under `/__sim/`. The path is what callers and access logs see. The tag is what the route table carries as data (`server.RouteDescriptor.Tags`). One startup error lists every violation:

```
app.Options.PostRegisterRoutes rejected the route table: route under /__sim/ lacks the "simulator" tag: POST /api/v1/__sim/peer/tokens (module tokens)
```

- **To add a simulator,** register it under `/__sim/...` **and** pass `server.WithTags("simulator")`. [cmd/api/route_policy_test.go](../cmd/api/route_policy_test.go) builds the real route table from `getModulesToLoad()`, so CI fails when either marker is missing, before `make run` does. `cmd/tenant-family-demo` installs the same rule, and its `main_test.go` checks its own table.
- **Not every simulator is a route.** The VTS Issuer peer must answer a bare compact as `application/jose`, which no taggable route can do, so it is the relay client's in-process transport (see [JOSE Middleware](#jose-middleware-nested-jwe-of-jws)) and never appears in the route table.
- **The hook can veto but not gate.** A hook cannot add or drop a route, so it cannot make simulators development-only. The tokens relays call their simulators in-process in every environment, so a "no `/__sim/` outside development" rule would refuse every non-development boot. So each module that owns a development-only simulator guards it inside the module, the only place that can decline to register a route: the activity poison simulator, the logproof routes (which also need the `custom.logproof.enabled` opt-in) and the partner portal's token mint.

## Transactional Outbox Pattern

The products module demonstrates reliable event publishing using the **dual-write pattern**. When creating or deleting a product, the business data and an outbox event are committed in the same database transaction. A background relay (provided by the `outbox` framework module) polls the outbox table and publishes events to RabbitMQ.

```go
// In service — transactional create:
tx, _ := db.Begin(ctx)
defer tx.Rollback(ctx)
repo.CreateTx(ctx, tx, product)
outbox.Publish(ctx, tx, &app.OutboxEvent{
    EventType:   "product.created",
    AggregateID: product.ID,
    Payload:     product,
})
tx.Commit(ctx)
```

**Config:** See `outbox:` section in [config.yml](../config.yml).

**The relay reports once per window** (go-bricks main `504b498d`, C72.30). It is a `scheduler.Windowed` job. At `log.level: info` each replica writes one `Job 'outbox-relay' window summary` line per `scheduler.summary.window` (default 5m), plus a `failing edge` line when the relay turns failing or fails on a new key, at most 2 per window: ERROR when the run errored, WARN otherwise. It also exports four counters: `outbox.relay.cycles`, `outbox.relay.led`, `outbox.relay.records` and `outbox.relay.unrecorded`. On a scheduled run, its per-run `completed …` / `failed after …` lines (before this pin INFO, WARN when slow, ERROR on failure), its skip WARN and `Outbox relay cycle completed` are now all DEBUG, so an alert on a relay ERROR moves to the failing-edge line or the window line's `runs.failing`. A row that is NACKed or poisoned still counts as a successful run in `job.execution.total`, so watch `outbox.relay.records` for those.

**The demo owns the outbox DDL** (`outbox.autocreatetable: false`). go-bricks v0.61.0 (ADR-088) reshaped the ledger — rows gained `seq` and `lane`, plus a companion `gobricks_outbox_leader` table so one replica drains — and framework autocreate only ever CREATEs a missing table, never ALTERs an existing one. `migrations/V3__upgrade_outbox_ledger.sql` carries that shape, so **run `make migrate` before `make run`**, on a fresh volume as well as a retained one.

**Framework modules registered in main.go:**
- `scheduler.NewModule()` — provides the job scheduler for the outbox relay
- `outbox.NewModule()` — provides `deps.Outbox` (OutboxPublisher)

**Event types:** `product.created`, `product.updated`, `product.deleted`
**Exchange:** `product-events` (topic, durable) declared with `decls.DeclareTopicExchange` in products module's `DeclareMessaging()`

## Scheduled Job Under an Advisory Lock (Database Session)

The products report job ([internal/modules/products/job/report_job.go](../internal/modules/products/job/report_job.go)) demonstrates the **database Session door** (go-bricks v0.65.0, ADR-112): `db.Session(ctx)` returns a handle pinned to ONE physical connection, for session-scoped state a pool would silently lose. Here that state is a PostgreSQL advisory lock that elects one runner across replicas. The scheduler only stops the SAME job overlapping inside one process, and every replica ticks on its own.

```go
// Execute returns a named err, so the deferred unlock can report its failure.
sess, err := db.Session(ctx) // db is ctx.DB(), the job's context-aware handle
if err != nil {
    return fmt.Errorf("report job: open session: %w", err)
}
defer sess.Close() // deferred first, so it runs LAST
var acquired bool
if err = sess.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", ReportLockKey).Scan(&acquired); err != nil {
    return fmt.Errorf("report job: try advisory lock: %w", err) // a failed query is not a skip
}
if !acquired {
    log.Info().Msg("Report job skipped: another replica holds the lock")
    return nil // a skip is not a failure
}
defer func() { // pg_advisory_unlock, runs BEFORE Close
    if unlockErr := releaseReportLock(ctx, sess); unlockErr != nil && err == nil {
        err = unlockErr
    }
}()
log.Info().Msg("Report job lock acquired")
return j.generate(ctx)
```

- **Lock, work and unlock share one Session.** Through the pool, the unlock can run on another backend and release nothing, while both statements still succeed.
- **Unlock before Close, on a detached context.** `Close` returns the connection to the pool without ending the backend. A lock left held would ride along on that pooled connection until it died. Runs on any other backend would skip the report, and a run that reuses that backend would re-acquire it: PostgreSQL stacks session advisory locks, so that run's single unlock leaves the stale lock held. The unlock is registered as soon as the lock is held and runs on `context.WithoutCancel(ctx)` bounded to 5s, so a shutdown mid-report still releases it.
- **Non-blocking on purpose.** `pg_try_advisory_lock`, not `pg_advisory_lock`: the replica that loses skips this tick instead of queueing a second report.
- **A Session holds one pool connection for the whole run** (25 per pool by default), so acquire it late and release it early. A lock that only has to span one transaction should use `pg_advisory_xact_lock` on an ordinary transaction, with no Session.
- **The key is database-wide.** `ReportLockKey` (`0x52505254`, ASCII "RPRT") shares one bigint namespace with every client of the database.

**Testing:** `dbtest.TestDB.ExpectSession()` queues a strict `TestSession` with its own query expectations, and `dbtest.AssertSessionClosed` checks the release. `job/report_job_test.go` also asserts that the pool saw no statement and that the unlock ran on a live context after cancellation.

**Proof:** `make advisory-lock-demo` runs [scripts/advisory-lock-demo.sh](../scripts/advisory-lock-demo.sh). It starts two extra replicas on `REPLICA_PORTS` (default `8081 8082`) with `custom.products.report.hold` set (env `CUSTOM_PRODUCTS_REPORT_HOLD`, script `HOLD`, default `8s`), so the winner keeps the lock long enough for the loser to find it held. It then fires `POST /api/v1/_sys/job/test-job` at both replicas at once and waits for their first scheduled tick. Each time, exactly one replica logs `Report job lock acquired` and the other logs `Report job skipped: another replica holds the lock`, while `pg_locks` shows one holder — and none once the winner logs `Report job lock released`, checked while both replicas are still up. `GET /api/v1/_sys/job` (list) and `POST /api/v1/_sys/job/:jobId` (manual trigger) are the scheduler's system endpoints. While `scheduler.security.cidrallowlist` is empty they admit exactly `127.0.0.1` and `::1`, and refuse a loopback request that carries a proxy header (go-bricks v0.75.0). The hold is a demo knob and `make run` leaves it unset.

## KeyStore RSA Signing

The webhooks module demonstrates the **KeyStore** brick — named RSA key pairs loaded from DER files at startup. The signing service uses `deps.KeyStore.PrivateKey("webhooks.signing")` to sign and `PublicKey("webhooks.signing")` to verify payloads.

```go
// Sign a payload
privKey, _ := keyStore.PrivateKey("webhooks.signing")
sig, _ := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, hash)

// Verify a signature
pubKey, _ := keyStore.PublicKey("webhooks.signing")
err := rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, hash, sig)
```

The name is also on the wire: every signed payload carries it as `keyName`, so a verifier outside this service sees `webhooks.signing`. The service reads the key on each request, not at startup, so a boot with the entry missing passes and the first sign or verify call fails; exercise one after any keystore change.

**Entry names are dotted paths (go-bricks ADR-144).** YAML writes a name as nested maps, and the path below `keystore.keys` joined with `.` is the name: `keys: {tokens: {our: {public: …, private: …}}}` is the entry `tokens.our`, and `tokens` is a namespace, because only a node holding `public`, `private`, `secret` or `pkcs12` is an entry. The environment reaches the same path (`KEYSTORE_KEYS_TOKENS_OUR_PRIVATE_VALUE`), so every demo name can be set from any shell. An ordinary entry's name is used verbatim: as the `app.KeyStore` argument (`webhooks.signing`), the `jose:` tag value and the wire `kid` (`tokens.our`, `tokens.peer`). A sealing entry is a **generation** of a family, not the family: the family is the name without its final `v<N>` segment. The `seal:` tag and the inbox key prefix name the family (`seal:"sign=payments.sign,encrypt=payments.encrypt"`, inbox key `payments.sign:<jti>`), while the provisioned entry and the wire `kid` are the generation (`payments.sign.v1`, `payments.encrypt.v1`). The demo's entries are `webhooks.signing`, `tokens.our`, `tokens.peer`, `payments.sign.v1` and `payments.encrypt.v1`; [wiki/KEYSTORE_DOTTED_NAMES.md](KEYSTORE_DOTTED_NAMES.md) records the rename from the flat names and the operator cutover, including the drain the sealing families need.

**Config:** See `keystore:` section in [config.development.yaml](../config.development.yaml).
**Key generation:** `make generate-keys` creates DER files in `certs/` (gitignored). The DER file names are not the entry names: `certs/payments_sign_v1_public.der` backs `payments.sign.v1`.

## JOSE Middleware (Nested JWE-of-JWS)

The tokens module ([internal/modules/tokens/](../internal/modules/tokens/)) demonstrates the framework's JOSE middleware on a Visa Token Services–style integration. Both directions are exercised:

- **Inbound**: request body is a compact JWE-of-JWS. The framework decrypts with our private key, verifies the inner JWS with the peer public key, then binds the plaintext into a struct before the handler runs.
- **Outbound**: response struct is sealed with our private signing key + peer public encryption key.
- **Outbound `JOSETransport`**: the relay endpoint wraps an `httpclient.Client` with `WithJOSE(...)` and POSTs to an in-process peer simulator, exercising the same code path a production app uses to call Visa. The nested and MLE relays address their simulators at an absolute URL built in `Init` from `deps.Config.Server` (scheme from `server.tls.enabled`, `server.host` with a wildcard dialed as `localhost`, `server.port`, `server.path.base`) plus the route constants `handlers.PeerSimulatorPath` / `handlers.MLEPeerSimulatorPath`, so a boot on another port (`SERVER_PORT=18081`) keeps both relays working.

```go
// Both halves of the integration must declare matching jose: tags. Asymmetric
// declaration (only request OR only response tagged) panics at startup.
type TokenizeRequest struct {
    _   struct{} `jose:"decrypt=tokens.our,verify=tokens.peer"`
    PAN string   `json:"pan" validate:"required,min=13,max=19"`
}

type TokenizeResponse struct {
    _     struct{}      `jose:"sign=tokens.our,encrypt=tokens.peer"`
    Token *domain.Token `json:"token"`
}
```

**Module registration order matters:** `keystore.NewModule()` must be registered before any module that declares `jose:`-tagged routes. The framework auto-wires a `jose.KeyStoreResolver` into the handler registry only when `deps.KeyStore` is populated.

**Outbound transport wiring:**
```go
// Build returns (Client, error) as of v0.56.0: it rejects unsafe transport
// composition and (v0.57.0) validates both JOSE policies, so no separate
// Policy.Validate() pre-check is needed at the call site.
client, err := httpclient.NewBuilder(logger).
    WithJOSE(httpclient.JOSEConfig{
        Outbound: outbound, // sign with our key, encrypt to peer
        Inbound:  inbound,  // decrypt with our key, verify peer signature
        Resolver: jose.NewKeyStoreResolver(keyStore),
    }).
    Build()
if err != nil {
    return nil, fmt.Errorf("build relay client: %w", err)
}
```

**Keystore source styles:** in development every keystore half uses `file:` (DER on disk): `make generate-keys` writes the pairs to `certs/` (gitignored) and touches no tracked file. The `value:` source (base64 DER) is how a non-development deploy delivers keys, typically from a secret manager (AWS Secrets Manager, Vault) projected into the pod environment as `KEYSTORE_KEYS_<NAME>_{PUBLIC,PRIVATE}_VALUE`; see [wiki/DEPLOYING.md](DEPLOYING.md).

**Bare-JWE / Visa MLE (v0.64.0, ADR-107 + #1585):** the MLE relay endpoint exercises the second seal mode — `jose.Policy{Mode: jose.SealModeBareJWE}` is encrypt-only `JWE(payload)` (no inner JWS), paired with `httpclient.VisaMLEEnvelope()` on `JOSEConfig.Envelope`, which wraps the compact as `{"encData":"<compact>"}` `application/json` on the wire and unwraps inbound responses by shape. Bare mode admits `A128GCM` (via a direct `go-jose/v4` import — no go-bricks alias) and stamps `iat` in milliseconds when `IATMillis: true`. Two invariants shape the demo: bare mode does **not** authenticate the sender (no signature — production pairs it with mTLS / X-Pay-Token), and there is no `mode` key in the `jose:` struct-tag grammar, so a server route cannot select bare mode — the MLE peer simulator binds the envelope as plain JSON and opens/seals manually with `jose.Open`/`jose.Seal`. See [internal/modules/tokens/service/mle_relay_service.go](../internal/modules/tokens/service/mle_relay_service.go).

**JWS-of-JWE / VTS Issuer (v0.65.0, ADR-111 + #1610/#1623):** `POST /api/v1/tokens/vts-issuer-relay` exercises the third seal mode — `jose.Policy{Mode: jose.SealModeJWSofJWE}` encrypts first and signs the compact JWE: an outer JWS (`PS256`, `typ: JOSE`, `cty: JWE`, `iat` in seconds, fixed by the mode) over the inner JWE bare mode builds (`A256GCM`, `Policy.Typ`, millisecond `iat` under `IATMillis`, no `cty` even though `WithJOSE` fills `Policy.Cty`). No `Envelope`: the compact is the body, `application/jose`, both ways. Three rules shape the code:
- **`SigAlg: josev4.PS256` is explicit on both policies.** Visa requires PS256; `httpclient.Builder.Build` fills an unset `SigAlg` with `jose.DefaultSigAlg` (RS256), so omitting it builds and seals and is rejected only by the partner. Inbound, `SigAlg` is a pin, not an allowlist: `Open` refuses any other outer `alg` (`JOSE_ALGORITHM_DISALLOWED`) before touching a key.
- **Verify before decrypt.** `Open` refuses a non-3-segment body (`JOSE_OUTER_NOT_JWS` — the nested and bare shapes are poison here, never a fallback), a bad signature, or an outer header without `cty: JWE` before the private key is used.
- **Key separation.** An inner JWE lifted out of a signed body decrypts on a bare-JWE route that shares its decrypt kid, where nothing authenticates the sender. The demo reuses `tokens.our`/`tokens.peer` across all three modes and is saved only by the MLE policies' `A128GCM` pin (this mode's inner JWE is `A256GCM`); `TestVTSIssuerInnerJWERefusedOnBareRoute` pins that. Production gives each mode its own kids.

**Why the VTS Issuer simulator is a transport, not a `/__sim/` route:** a typed go-bricks route (the only kind that takes `server.WithTags("simulator")`) always JSON-encodes its result, and the raw door `RouteRegistrar.Add` could answer `application/jose` but takes no route options, so its descriptor carries no tags; no `jose:` tag selects this mode either. Rather than wrap the compact in a JSON envelope Visa does not send, `service.VTSIssuerPeerSimulator` implements `http.RoundTripper` and is passed to `WithTransport` — the base slot below `JOSETransport` that production fills with its mTLS transport. Seal, retry loop, peer-labelled metrics, verify-then-decrypt and the plaintext-2xx refusal all run unchanged; only the dial is replaced. The relay addresses `http://vts-issuer-peer-sim.invalid/tokens` (RFC 6761: never resolves), so a client that lost that transport fails at DNS rather than reaching a real host. See [internal/modules/tokens/service/vts_issuer_relay_service.go](../internal/modules/tokens/service/vts_issuer_relay_service.go).

**Helper CLI:** request bodies for `curl` come from the framework's `seal-payload` CLI (go-bricks v0.65.0, #1615/#1620). It replaced the demo's own `cmd/seal-payload`, which could only do nested mode. Both targets read JSON on stdin and print only the sealed body, so it pipes into `curl --data-binary @-`:

- `make seal-payload` plays the peer for `POST /api/v1/tokens`. It is a nested JWE-of-JWS that signs with `certs/tokens_peer_private.der` (`-sign-kid tokens.peer`, the route's `verify=`) and encrypts to `certs/tokens_our_public.der` (`-encrypt-kid tokens.our`, its `decrypt=`).
- `make seal-mle` mints a Visa MLE body for `POST /api/v1/__sim/peer/mle`: `-mode bare -enc A128GCM -typ JOSE -iat-ms -envelope visa-mle`, encrypted to `certs/tokens_peer_public.der` (`-encrypt-kid tokens.peer`), which is the key the MLE peer simulator opens with. Nothing is signed. This is the same header shape as `NewMLEOutboundPolicy`.

[scripts/seal-payload.sh](../scripts/seal-payload.sh) runs with `GOWORK=off` and resolves the CLI version with `go list -m` from `go.mod`, so there is no second pin to drift. The script repeats the module's kids, so a kid rename has to touch it too (the server reports drift as `JOSE_KID_UNKNOWN`). The CLI only seals and never opens a reply; the relay endpoints are what decrypt.

```bash
printf '%s' '{"pan":"4111111111111111"}' | make seal-mle | \
  curl -s -X POST http://localhost:8080/api/v1/__sim/peer/mle \
       -H 'Content-Type: application/json' --data-binary @-
```

**PAN-bearing requests in logs (go-bricks v0.65.0, ADR-110):** `TokenizeRequest`, `PeerSimRequest`, `RelayRequest` and `MLERelayRequest` implement `logger.Redactor` with a value receiver, so a filtered logger handed the whole struct — the decrypted JOSE request or a plaintext relay body — renders `{"last4":"…"}` and never the PAN. Same rules as the payments card (see [Sealed Messages](#sealed-messages-jwe-of-jws-on-amqp)): it backs up `log.sensitivefields`, it is consulted only at `Interface`/`WithFields`, and it does not make logging request bodies acceptable. It cannot reach bytes that were already marshaled, so the relays' outbound `httpclient` body preview stays covered by the `pan` needle. [internal/modules/tokens/handlers/pan_redaction_test.go](../internal/modules/tokens/handlers/pan_redaction_test.go) pins all four types.

**Reference:** [go-bricks v0.77.0 llms.txt](https://github.com/gaborage/go-bricks/blob/v0.77.0/llms.txt) JOSE section for the full API surface, error-code table, and security invariants.

## Sealed Messages (JWE-of-JWS on AMQP)

The payments module ([internal/modules/payments/](../internal/modules/payments/)) demonstrates **payload sealing**: one declared Subject field crosses the broker encrypted while its siblings stay readable for routing and DLQ triage, and the producer signs the whole document. The typed publish and consume doors engage sealing from the tags alone — no call site touches go-jose.

```go
// The import gate `_ "github.com/gaborage/go-bricks/messaging/sealed"` registers
// the codec; without it a seal-tagged declaration fails Validate at startup with
// messaging.ErrSealingNotLinked.
type PaymentAuthorized struct {
    _        struct{}    `seal:"sign=payments.sign,encrypt=payments.encrypt"`
    OrderID  string      `json:"orderId" validate:"required"`
    Amount   int64       `json:"amount" validate:"required,gt=0"` // minor units
    Currency string      `json:"currency" validate:"required,len=3,alpha"`
    Card     CardDetails `json:"card" seal:"subject"` // "card" is the signed sp entry
}
```

Ordering is the security decision: **encrypt the Subject first, then sign the whole result** — signing a plaintext PAN would be a confirmation oracle, so the signature always covers ciphertext. `delivery.Body` is one compact JWS whose payload is the business JSON with the `card` member replaced in place by a compact JWE, and `typ: vnd.gobricks.sealed.v1+json` is the only sealed marker (there is no `x-sealed` AMQP header). The tag names **Logical kids**, never key generations: the keystore holds `payments.sign.v1` and `payments.encrypt.v1` (a dotted family names its generations `<family>.v<N>`, ADR-144), the wire carries `kid: payments.sign.v1` with inner `kid: payments.encrypt.v1` and `iss: payments.sign.v1`, the inbox key is `payments.sign:<jti>`, and with a single generation provisioned the producer auto-activates it — so this demo ships no `messaging.seal.active` selector, only a commented-out one in [config.yml](../config.yml) for the rotation story (rotation flips the selector; the tag never changes). Lane rules: sealing rides the classic typed lane only — `DeclareTypedPublisher[T]` plus `DeclareTypedConsumerWithMeta` (the meta-less consume door refuses a seal-tagged `T`, since `Meta.DedupKey()` is what the inbox dedups on), while streams typed declarations refuse a seal-tagged `T` and `outbox.Publish` refuses a seal-tagged struct payload with `outbox.ErrSealedPayloadNeedsBytes` (that lane takes `publisher.Seal(ctx, evt)` bytes instead).

**Module registration order matters:** `keystore.NewModule()` and `inbox.NewModule()` must both be registered before the payments module — the seal runtime resolves key material from `deps.KeyStore` at declaration time, and the sealed consumer dedups through `deps.Inbox.ProcessOnce` on the `<sign family>:<jti>` key (the module's `Init` fails fast when `deps.Inbox` is nil). The ledger lives in the framework-default `gobricks_inbox` table.

**Proof:** `make show-sealed-message` publishes one payment, then reads the message off the consumerless `payments.authorized.tap` queue via the RabbitMQ management API and prints the raw body, its decoded JOSE headers and the still-clear routing fields — asserting the PAN appears nowhere on the wire. It then opens the same bytes with `open-event` and the consumer half of the keys (see below), asserting that the verified envelope and clear fields match the decoded wire view and that the card renders as `"<redacted>"`. See [scripts/show-sealed-message.sh](../scripts/show-sealed-message.sh).

**Card data in logs (go-bricks v0.65.0, ADR-110):** `domain.CardDetails` implements `logger.Redactor` with a value receiver. `RedactedForLog()` returns `{last4}` only, the one card fragment `Last4` allows in a log line, so a whole `CardDetails`, `PaymentAuthorized` or `service.AuthorizeRequest` handed to a filtered logger's `Interface` or `WithFields` renders that shape, never the PAN, the expiry or the holder's name. The HTTP body's `handlers.CardRequest` renders the same view by delegating to it, which also covers a whole `AuthorizePaymentRequest`: the `pan` needle alone would mask the PAN there but leave the expiry and the holder in clear. This hardens the masking already in place and replaces none of it: the consumer still logs `cardLast4` explicitly, and `log.sensitivefields: [pan]` still masks any field named `pan`. The hook is not consulted at `Err`, through `Msgf` or by an unfiltered logger. Its result is filtered by the needle list again, so its keys must never contain `pan`. [internal/modules/payments/domain/card_redaction_test.go](../internal/modules/payments/domain/card_redaction_test.go) and [internal/modules/payments/handlers/card_redaction_test.go](../internal/modules/payments/handlers/card_redaction_test.go) log each struct through the app's filter and through the framework default (which has no `pan` needle), and assert that no digit run longer than four reaches the sink.

**Minting sealed events outside the app:** `make seal-event-demo` runs
[scripts/seal-event-demo.sh](../scripts/seal-event-demo.sh), which uses the
framework's `seal-event` CLI (v0.63.0, #1417) to build event bodies in the shell
from `certs/payments_sign_v1_private.der` (sign PRIVATE) plus
`certs/payments_encrypt_v1_public.der` (encrypt PUBLIC) — the producer half of
both families — and publishes them to `payment-events` / `payment.authorized`
through the RabbitMQ management API. It demonstrates the three consumer-side
behaviors the in-app `POST /payments/authorize` flow cannot show: an
externally-minted body is opened (acceptance is key material plus declaration
agreement, never process identity); republishing the SAME bytes trips inbox
dedup on the stable `<sign family>:<jti>` key (every HTTP call mints a fresh
`jti`, so two calls never collide — only a replayed body does); and a body sealed
with a wrong `-event-type` is refused at open-rule 7 with
`SEAL_EVENT_TYPE_MISMATCH` and parks on `payments.authorized.dlq`. The broker
records only the `x-death` rejection. The `SEAL_*` code lives in the app log, as
a `*messaging.PayloadError` at stage `open`. The script's step 5 also reads it
back off the parked bytes with `open-event` (below): exit `3` plus
`SEAL_EVENT_TYPE_MISMATCH` under the consumer's declared type. A control run
under the sealed type opens cleanly, which shows that rule 7 alone refused it.

```bash
printf '%s' "$DOCUMENT" | go run github.com/gaborage/go-bricks/cmd/seal-event@v0.77.0 \
  -sign-key-file certs/payments_sign_v1_private.der \
  -encrypt-key-file certs/payments_encrypt_v1_public.der \
  -sign-kid payments.sign.v1 -encrypt-kid payments.encrypt.v1 \
  -subject card -event-type payment.authorized
```

`-tenant-id` is omitted on purpose: `multitenant.enabled` is false here, so the
signed `tid` carries no rule and is only surfaced on the envelope.

**Opening sealed events outside the app (v0.65.0, #1640 + #1633):** the
framework's `open-event` CLI mirrors `seal-event`. It verifies and decrypts one
body through `sealed.OpenDocument`, the type-free door that runs the typed
consume door's open rules in the same order with the same `SEAL_*` codes. It
takes the **consumer** half: `certs/payments_sign_v1_public.der` (sign PUBLIC) and
`certs/payments_encrypt_v1_private.der` (encrypt PRIVATE). Both scripts drive it
through [scripts/lib/open-event.sh](../scripts/lib/open-event.sh):

- **Install, never `go run`.** `install_open_event` runs
  `GOBIN=<scratch> go install …/cmd/open-event@${SEAL_EVENT_VERSION}`. `go run`
  collapses every non-zero exit of its child into its own `1`, and the scripts
  assert the real codes: `0` opened, `1` tool error, `2` usage, `3` refused.
- **Never `-print-subject`.** It prints the decrypted card, PAN included, and is
  a fixture-only hatch. `open_event` refuses the flag in every spelling. The
  default renders the subject member as the fixed literal `"<redacted>"`, with no
  length hint. Under `-json` it travels HTML-escaped as `"\u003credacted\u003e"`,
  which `jq` decodes to `<redacted>`, so compare the decoded value, never the raw
  bytes. `assert_redacted` greps the
  captured stdout and stderr for the PAN before either is printed.
- **Kids are declared, not peeked.** `-sign-kid` and `-encrypt-kid` are required
  flags, never read from the unauthenticated header. After a rotation,
  show-sealed-message takes `OPEN_SIGN_KID` / `OPEN_ENCRYPT_KID` (for example
  `payments.sign.v2`), checks each is a `<family>.v<N>` generation of its family,
  and derives the key file from the keystore's DER naming using the kid's last
  segment (`v2` -> `certs/payments_sign_v2_public.der`).
- **`-tenancy disabled`** is passed explicitly: `multitenant.enabled` is false.
- **The seal-event demo matches the parked message by bytes.** The DLQ is durable
  and accumulates across runs, so the script peeks up to `DLQ_PEEK_MAX` messages
  (`ack_requeue_true`) and opens the one that is byte-identical to the body it
  minted, not the head.
- **Rule 9 can be reached from the consumer side.** open-event with
  `-subject amount` refuses a valid body with `SEAL_MANIFEST_MISMATCH`, which is
  consumer declaration drift. seal-event cannot mint that case.

```bash
open-event \
  -sign-key-file certs/payments_sign_v1_public.der \
  -encrypt-key-file certs/payments_encrypt_v1_private.der \
  -sign-kid payments.sign.v1 -encrypt-kid payments.encrypt.v1 \
  -subject card -event-type payment.authorized -tenancy disabled -json < body.txt
```

**Reference:** framework [wiki/sealing.md](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/sealing.md) (its "Minting test events" and "Inspecting sealed events" sections cover the two CLIs) and [ADR-097](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/adr_097_sealed_amqp_messages.md) for the envelope table, the opener's rule order and error codes, the tenancy rules, and the rotation runbooks.

## Topology Self-Repair (exchange loss, go-bricks v0.67.0 / v0.69.0)

As of go-bricks v0.67.0 (#1776/#1779, ADR-113 amendment) an AMQP exchange deleted under a live app **heals itself**. Every pooled publisher drives the topology redeclare pass, not only the consumer: the first publish into the hole takes the broker's 404 on the publisher's channel, the client opens a replacement channel, and that channel wakes the registry, which re-declares every exchange, queue and binding over its own connection (INFO `Messaging topology redeclared on new channel`). The publish retries on the new channel. Before v0.67.0 nothing triggered that pass, and every later publish failed with `ErrPublishRetriesExhausted` until a restart. Both publishing paths here share the single-tenant pooled publisher, so a payment or an outbox drain of a product write repairs `payment-events` and `product-events` alike.

- **The repair is not atomic, and payments now say so.** The pass declares exchanges, then queues, then bindings. The payments publisher is `Mandatory` (go-bricks v0.69.0, #1835, ADR-122). A payment published after `payment-events` is back but before a queue is re-bound is returned by the broker and retried on a 100ms backoff within `messaging.reconnect.maxpublishattempts` (default 5, about 0.4s). If its last attempt is returned too, it fails with `ErrPublishRetriesExhausted` wrapping `messaging.ErrPublishUnroutable`, and the handler answers **500** `INTERNAL_ERROR`. Before v0.69.0 the same publish was broker-acked and dropped while the caller got **202**.
- **What `Mandatory` does not close.** It means "routed to at least one queue", and bindings replay in declaration order (`payments.authorized`, then the tap), so a publish landing between the two reaches the consumer but not the tap. A redeclare slower than the retry budget turns would-be losses into 500s. amqp091 drops a return if its 256-slot buffer stays full for 5s, and that publish reads as routed. A return that arrives after a 30s confirm timeout can fail a publish that was delivered (ADR-122). There is no idempotency key, so a client that retries a 500 mints a new `orderId`. Still treat a deleted exchange as an incident and reconcile the payments authorized during the repair.
- **`product-events` has no bound queue** in this demo, so every product event is unroutable by design and must never be `Mandatory`; the outbox relay cannot publish `Mandatory` anyway (upstream #1819). Its repair proves the relay's publishes are confirmed again, not delivered.
- **The streams lane does not self-repair.** `product-activity` (port 5552) is declared at startup only; a deleted stream, or a broker wipe, needs an app restart. As of v0.69.0 (#1830, ADR-123) a lost stream is reported once per consumer and publisher at ERROR (`Stream consumer closed unexpectedly and will not reconnect ...`), the `streams` kind stays unhealthy on `/_sys/health-debug` until the restart (it is non-critical, so `/ready` stays 200), and the lost consumer's shutdown offset flush is skipped, so the restart replays from the last commit.

**See it:** `make redeclare-demo` ([scripts/topology-repair-demo.sh](../scripts/topology-repair-demo.sh)) publishes a payment, deletes `payment-events` through the management API, publishes into the hole, and shows the exchange and both bindings back and a post-repair payment on the tap; then it deletes `product-events` and lets the outbox relay repair it. It asserts that a 202 from the publish into the hole reaches the tap, and reports a 500 as unconfirmed, on the tap or not, without failing: a 500 can follow a delivery. The payment body carries a documented test PAN and is never echoed. **Measure it:** `make loadtest-topology-repair` ([loadtests/topology-repair.ts](../loadtests/topology-repair.ts), see [wiki/LOAD_TESTING.md](LOAD_TESTING.md)) deletes both exchanges under constant-arrival traffic and reports "Lost in repair window" (202s that never reached the tap) and the payments 5xx answered in the window, as numbers. Neither is a threshold, but the 500s count toward the payments error-rate threshold, which a slow redeclare can trip. Both honour `APP_URL` and `RABBIT_MGMT` / `RABBIT_USER` / `RABBIT_PASS`.

## Streams & Super-Streams (native RabbitMQ stream protocol)

The activity module ([internal/modules/activity/](../internal/modules/activity/)) demonstrates the **native stream lane** — RabbitMQ's stream protocol on port 5552 (`rabbitmq_stream` plugin), not the AMQP lane on 5672. Streams are append-only replicated logs: reads are non-destructive, positions are offsets, and the broker itself remembers where a named consumer got to, so a restart resumes instead of replaying from scratch.

The demo declares one **super stream** — `product-activity`, 3 partitions, which the broker materializes as `product-activity-0` … `product-activity-2` — publishes to it keyed by product ID, and projects it back through a typed consumer:

```go
// The lane is opt-in at the build graph (ADR-091): importing
// github.com/gaborage/go-bricks/messaging/streams is what registers the runtime.
// A `messaging.streams.uri` with no import anywhere in the build fails startup with
// app.ErrStreamsNotLinked. Any import of the package links the lane:
// internal/modules/activity/module.go imports it by name and uses it, because the
// module declares topology. A blank `_` import is what a process that declares no
// topology of its own would need.
func (m *Module) DeclareStreams(decls *streams.Declarations) {
    // Streams never shrink when consumed — retention is explicit or there is none.
    decls.DeclareSuperStream("product-activity", 3, &streams.StreamSpec{
        MaxAge: 24 * time.Hour, // applies to every partition
    })

    // Hold the handle: there is no ModuleDeps field and no accessor to look one up again.
    m.publisher = decls.DeclareSuperStreamPublisher(&streams.SuperStreamPublisherOptions{
        SuperStream: "product-activity",
    })

    // Decode (JSON) -> validate (the same `validate` tags HTTP handlers use) -> handler.
    // WithMeta is how a typed handler still reads msg.Stream (the partition) and msg.Offset.
    streams.DeclareTypedSuperStreamConsumerWithMeta(decls, &streams.SuperStreamConsumerOptions{
        SuperStream: "product-activity",
        Name:        "product-activity-projector", // the offset-tracking key, per partition
        Start:       streams.OffsetFirst(),
    }, m.service.Project) // func(ctx, domain.ProductActivity, *streams.Message) error
}

// RoutingKey picks the partition. Same product -> same partition -> ordered per product.
err := m.publisher.Publish(ctx, &streams.PublishMessage{
    Data:       payload,
    RoutingKey: activity.ProductID,
})
```

**Semantics that shape the handler:**
- **At-least-once, with batched offset commits → handlers must be idempotent.** An offset is committed only *after* its handler returned successfully, and then only in batches: every `offsetstore.countbeforestorage` successes (framework default 500; this demo lowers it to 10 so the count-driven commit is reachable at demo volume — the 5s flush would commit either way), every `offsetstore.flushinterval` (5s), and once more as a final flush at shutdown. That flush narrows the replay window without closing it, so a crash re-delivers everything after the last stored offset.
- **A super-stream handler is called concurrently across partitions → it must be goroutine-safe.** Each partition is its own connection with its own delivery loop: sequential and ordered *within* a partition, concurrent *between* them. There is no worker pool and no handler timeout — bound your own slow work with `context.WithTimeout`.
- **Poison is skipped, never parked (ADR-092).** A body that fails to decode, or decodes but fails `validate`, is deterministic poison: it fails the same way on every attempt and every replica. The lane returns it `Permanent` (no in-place retry whatever `Retry` says), never parks it in the hold ledger, and skips its offset. It survives only in the failure log line and the consume metric — match the two modes with `errors.Is` against `streams.ErrPayloadUndecodable` / `streams.ErrPayloadInvalid`. This is what `POST /api/v1/__sim/streams/poison` proves: the consumer logs and moves on rather than stalling the partition. "Skips" means the handler is never retried, not that the offset is committed: the poison offset is never stored, so a poison message that is the last one on its partition is delivered again, and logged again at ERROR, at every restart until a later good message on that partition commits past it. The simulator's default key `poison-demo` always lands on the same partition, so an ERROR at boot after the poison demo is this replay, not an unclean restart.
- **A stored offset always wins over `Start`.** At startup — and at each SAC promotion — the framework asks the broker for the consumer name's stored offset and resumes at `stored + 1`. `OffsetFirst()` therefore replays the whole log only on the *first* run under that consumer name; after that it is ignored. A failed offset query never silently falls back to `Start`.
- **Routing is murmur3, and that is a compatibility guarantee.** The client hashes `RoutingKey` with murmur3 under RabbitMQ's shared seed, modulo the partition list — the cross-client default, so the Java, .NET and Python clients place the same key on the same partition. `msg.Stream` reports the partition a message actually reached.

**Two traps:**
- **Changing the partition count on an existing super stream is accepted silently.** Where `DeclareStream` surfaces a retention mismatch as precondition-failed and aborts startup, the client swallows "already exists" for super streams — an edited `partitions` value neither reshapes the topology nor fails, and the service just keeps consuming the partitions that exist. (The count is also the murmur3 divisor, so changing it would move existing keys anyway.) Change it by declaring a *new* super stream and cutting over.
- **Under Docker port mapping you need `addressresolver`.** Without it the client dials the address the broker advertises in its metadata response, which is unreachable from outside the container. Both `host` and `port` are set, or neither.

**Lane rules:**
- **Sealing is refused on this lane.** All four typed stream entry points panic at declaration on a `seal:`-tagged `T` — payload sealing is classic-lane only, and a stream consumer decoding a sealed body as plaintext would poison every delivery silently. Sealed events go through the AMQP typed consumer (see [Sealed Messages](#sealed-messages-jwe-of-jws-on-amqp)).
- **One publisher per target per process.** A second `DeclareSuperStreamPublisher` on `product-activity` panics at startup, which is why the poison simulator publishes through the *same* handle the products lane uses rather than declaring its own. The same rule is why a super stream listed in `outbox.superstreams` cannot also be published to directly — this demo lists none, so the direct publisher stays available.
- **Publishing is synchronous and confirmed.** `Publish` blocks until the broker confirms, the client fails, `ctx` expires, or the publisher closes. A `nil` means the broker acknowledged. An error *after* submission (context expiry, confirmation timeout, shutdown sweep) means the outcome is **unknown** — the message may still have landed — so retries are safe only because consumers are idempotent. A super-stream publisher also rejects an empty `RoutingKey` before touching the client: hashing `""` would pile every message onto one partition.
- **Publishing here is the best-effort lane, on purpose.** The products service publishes a `ProductActivity` after each successful create/update/delete through a narrow `ActivityRecorder` interface — declared products-side, so products and legacy compile without the activity module, and injected in [cmd/api/main.go](../cmd/api/main.go) only when both modules are enabled. A publish failure is logged at WARN and does **not** fail the HTTP request — the transactional outbox stays the reliable path for anything that must not be lost.
- **Best-effort still means the request waits.** That publish is synchronous and inline, so a broker in trouble blocks the product write's HTTP response for up to the service's 2s `publishTimeout` before the failure is swallowed; it is kept synchronous because moving it off-thread would let two events for one product id reorder on their shared partition. The outbox lane is the reliable path and never blocks on the broker.

**Config:** see the `messaging.streams` section in [config.development.yaml](../config.development.yaml) — `uri` (`rabbitmq-stream://…@localhost:5552/%2f`, never derived from `messaging.broker.url`), `addressresolver`, and `offsetstore.countbeforestorage`.

**Requires RabbitMQ 3.13+** — `DeclareSuperStream` is a 3.13-only command — plus the `rabbitmq_stream` plugin enabled and port 5552 published.

**Reference:** framework [wiki/streams.md](https://github.com/gaborage/go-bricks/blob/main/wiki/streams.md) for the full lane, plus [ADR-059](https://github.com/gaborage/go-bricks/blob/main/wiki/adr_059_streams_consumption.md) (consumption and skip-on-failure), [ADR-063](https://github.com/gaborage/go-bricks/blob/main/wiki/adr_063_streams_native_publishing.md) (native publishing), [ADR-091](https://github.com/gaborage/go-bricks/blob/main/wiki/adr_091_streams_opt_in_registration.md) (opt-in at the build graph) and [ADR-092](https://github.com/gaborage/go-bricks/blob/main/wiki/adr_092_typed_stream_consumers_skip_poison.md) (typed consumers skip poison).

## Consumer-Aware Readiness (`messaging.consumers.critical`)

Before go-bricks v0.65.0, `/ready` judged the messaging kind by its **publisher** alone, so a service whose AMQP consumer had silently detached stayed in rotation while its queue filled up. v0.65.0 tracks every declared consumer's subscription (#1684), and the opt-in key `messaging.consumers.critical` (#1686, ADR-114) lets that state fail readiness:

- **Consumer arm:** once a declared AMQP consumer (here only `payments.authorized`) is unsubscribed **and** its supervisor has failed **5** re-subscribes in a row, `/ready` answers 503. Five is the framework constant at which the `Consumer re-subscribe attempt failed` log turns WARN, and it is not configurable. A reconnect that recovers inside the streak never reaches the verdict.
- **Publisher arm:** the existing "is the leased publisher ready?" check becomes critical too, so a broker outage answers 503 **at once**, with no streak. That is why no config file sets the key, and [config.yml](../config.yml) carries only a commented example: turning it on is a per-environment decision (env `MESSAGING_CONSUMERS_CRITICAL=true`).
- **Not covered:** stream consumers (the activity projection). The streams kind is never critical.

Where to watch it:

| View | What it shows |
|------|---------------|
| `GET /api/v1/ready` → 200 | Exactly `{"status":"ready"}` (go-bricks v0.69.0, #1832, ADR-120). No counters, no kind names. |
| `GET /api/v1/ready` → 503 | Exactly `{"status":"not ready"}`. The blocking kind and its full error are only on the app's `Readiness check failed` log line (`component=messaging`). |
| `GET /_sys/health-debug` | The only view with the counters. It is off by default (`DEBUG_ENABLED=true` turns it on), served at the URL root, not under `/api/v1`, and access-controlled (`debug.allowedips` defaults to loopback). `data.components.messaging` shows `status`, `critical`, the arm that failed (`error` is `consumer re-subscribe exhausted` or `publisher not ready`) and, under `details`, `declared_consumers`, `subscribed_consumers`, `consumer_max_fail_streak` (worst current streak, `0` when healthy), `consumer_resubscribes` (cumulative successes) and `consumer_registries`. Bare numbers only: never which consumer. |
| OTLP gauges (v0.69.0, #1820) | `app.readiness.status` (`1`/`0` per `readiness.kind` and `readiness.critical`), `messaging.consumer.{registries,declared,subscribed,resubscribes,max_fail_streak}` and `messaging.streams.{consumers,publishers}`. No-ops unless the OTLP export is on, which `config.development.yaml` leaves off. `app.readiness.status` is the last verdict, refreshed only when `/ready` or the debug view is called. |

**Proof:** `make demo-consumer-readiness` runs [scripts/consumer-readiness-demo.sh](../scripts/consumer-readiness-demo.sh). The script:

1. Builds and boots its **own** app with `MESSAGING_CONSUMERS_CRITICAL=true`, plus `/_sys/health-debug` on loopback only. The debug view is required: since v0.69.0 it is the only place the counters are, and the script fails rather than fall back to `/ready`. Stop `make run` first: the script refuses a busy port.
2. Records the app user's vhost permissions with `rabbitmqctl list_user_permissions`.
3. Revokes **read on `payments.authorized` only**, with the read regex `^(?!payments\.authorized$).*`. Configure and write are unchanged, and every other queue and stream stays readable.
4. Closes the consumer's own AMQP connection through the management API. The broker checks permissions at subscribe time, not per delivery.
5. Polls the debug view while `consumer_max_fail_streak` climbs, and `/ready` for its status. Once the streak hits 5, `/ready` answers 503 with exactly `{"status":"not ready"}`, the debug view names the consumer arm, and the `Readiness check failed` log line names the kind (`component=messaging`).
6. Restores the **exact** recorded permissions and shows the recovery: `subscribed_consumers` back to `declared_consumers`, `consumer_resubscribes` +1, `/ready` 200 with `{"status":"ready"}`.

A trap restores the permissions on every exit, including Ctrl-C. The exact restore command is printed before anything changes, in case of a SIGKILL. The demo never stops the broker: the publisher arm would flip `/ready` at once and hide the consumer arm, and every product write would stall on its streams publish for up to 2s.

**Operating it:** gate **liveness** on `/health` (static), never on `/ready`, or a broker incident becomes a restart loop. Read ADR-114's threat note before enabling the key. Anyone who can make a consumer's re-subscribe fail five times running can take every replica out of the load balancer at once, for example by revoking consume, deleting the queue, or causing a `PRECONDITION_FAILED` that is skipped until restart.

**Reference:** framework [ADR-114](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/adr_114_critical_consumer_readiness.md), [wiki/messaging.md](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/messaging.md), and [ADR-120](https://github.com/gaborage/go-bricks/blob/v0.69.0/wiki/adr_120_internal_probe_listener_and_minimal_ready_body.md) for the status-only `/ready` body.

## External Exchanges (consuming from an exchange another service owns)

The partnerfeed module ([internal/modules/partnerfeed/](../internal/modules/partnerfeed/)) demonstrates the **single-declarer pattern** (go-bricks v0.67.0, #1773/#1774, ADR-119): one service owns an exchange and declares its shape, and every other service only binds to it or publishes through it. `partner-events` belongs to a partner service outside this repository, so the module *references* it instead of declaring it. Every other exchange in the demo is declared by the module that uses it.

```go
func (m *Module) DeclareMessaging(decls *messaging.Declarations) {
    if !m.enabled { // custom.partnerfeed.enabled — off by default
        return
    }
    // Name only: verified with a passive exchange.declare, never created.
    partner := decls.DeclareExternalExchange("partner-events")
    // The queue, its DLQ pair and the binding are this service's own.
    queue := decls.DeclareQueueWithDLQ("partnerfeed.stock.updated",
        &messaging.DeadLetterSpec{QueueType: messaging.QueueTypeQuorum})
    decls.DeclareBinding(queue.Name, partner.Name, "partner.stock.updated") // exact key, not a pattern
    messaging.DeclareTypedConsumer(decls, &messaging.ConsumerOptions{
        Queue: queue.Name, Consumer: "partnerfeed-stock-updated",
        EventType: "partner.stock.updated", Workers: 1,
    }, m.onStockUpdated) // func(ctx, domain.StockUpdated) error — decoded + validated first
}
```

**Semantics that shape the module:**
- **Verified on every declare pass, never created.** The startup pass and each ADR-113 redeclare pass on a new channel issue `exchange.declare` with `passive=true`: the broker answers declare-ok or 404. The owner's later declare of its real shape still succeeds, because this service never sends one. The startup log line is `External exchange verified` (INFO, `exchange=partner-events`).
- **Existence only.** A passive declare cannot see the owner's type or durability, so nothing checks them. That is why the binding uses an exact routing key, which routes the same through a direct or a topic exchange; a wildcard would silently match nothing on a direct one.
- **Name only.** `DeclareExternalExchange` takes no type, flags or `Args`, and `Validate()` refuses an external declaration that carries any of them.
- **No `configure` permission needed.** A passive declare creates nothing, so in production the broker user can be scoped to the entities the service really owns. The demo keeps the default dev user and does not show this.
- **One owner per declaration set.** All modules share one set, so a name that one module declares and another marks external fails startup with `declared locally and marked external in the same declaration set`. That is why the demo uses a new name rather than `product-events` or `payment-events`.
- **A missing exchange aborts startup.** The module declares a consumer, so the passive declare's 404 is fatal: `failed to declare exchange partner-events: Exception (404) Reason: "NOT_FOUND - no exchange 'partner-events' in vhost '/'"`. A publisher-only service would warn and continue instead.
- **`messaging.declare.externalwait` makes the abort wait** (#1774, default `0`, env `MESSAGING_DECLARE_EXTERNALWAIT`). On a 404 the startup declare pass re-runs with backoff (first gap `min(1s, externalwait/4)`, doubling to 5s) until the owner creates the exchange or the budget runs out. It logs one WARN, `Broker answered 404, re-running the startup declare pass until it succeeds or externalwait elapses`. It engages only for a service that declared consumers, only on a 404, and only on the control-plane startup pass. Two costs: a **mistyped** external name also spends the whole budget before failing, and the HTTP listener starts only after this pass, so a `startupProbe` must allow the first attempt, plus `externalwait`, plus one final attempt. The demo config carries it commented out.
- **At-least-once, one worker.** The handler only logs, so a redelivery is harmless; a handler that writes state would dedup first (for example `inbox.ProcessOnce` on the partner's `eventId`, through `DeclareTypedConsumerWithMeta`). `Workers: 1` keeps one SKU's stock updates in broker order, because a stock level is last-write-wins.
- **The partner's contract is validated at the boundary.** `domain.StockUpdated` carries `validate` tags. A body that fails decode or validation is nacked without requeue and parks on `partnerfeed.stock.updated.dlq`. `Quantity` is a `*int`, so a missing field is refused rather than read as zero stock.

**Why it is off by default:** no partner service runs locally. Switched on with the exchange absent, plain `make run` would abort on the 404. Switch it on with `CUSTOM_PARTNERFEED_ENABLED=true` (or `custom.partnerfeed.enabled: true`) only where something owns `partner-events`. The module is always registered in [cmd/api/main.go](../cmd/api/main.go) and reads the switch in `Init`, because `main` never sees the loaded config (`app.App` exposes no accessor).

**Proof:** `make external-exchange-demo` runs [scripts/external-exchange-demo.sh](../scripts/external-exchange-demo.sh). It starts its own app instance with the module on and plays the partner through the RabbitMQ management API, in three steps:
1. With the exchange absent and `externalwait` at 0, startup fails fast on the broker's 404.
2. With `externalwait` at 60s, the app logs the WARN and keeps its listener down. The script creates the exchange, and startup completes with `External exchange verified`, without a restart.
3. A `partner.stock.updated` event published to the exchange reaches the consumer.

Cleanup deletes the exchange, plus the queue, DLQ and DLX when the run created them. The script refuses to run while anything listens on the `APP_URL` port, so stop `make run` first. It honors `APP_URL` and `RABBIT_MGMT`.

**Reference:** framework [wiki/messaging.md](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/messaging.md#external-exchanges) ("External exchanges" and "Startup wait"), [ADR-119](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/adr_119_external_exchange_passive_verification.md), and [wiki/startup_defaults.md](https://github.com/gaborage/go-bricks/blob/v0.67.0/wiki/startup_defaults.md) for the probe sizing.

## Masked Paths and Correlated Framework Lines (go-bricks v0.73.0)

Four always-on logging behaviors landed in go-bricks v0.73.0. None has a config key; every service that serves HTTP through the framework gets them.

- **Inbound paths render from the matched route template (C73.29, ADR-167).** The access line's `url.path` and message, the span's `url.path` and the `path` of every framework WARN and ERROR print the template with each parameter as `REDACTED`: `GET /api/v1/legacy/products/<id>` logs `url.path=/api/v1/legacy/products/REDACTED`. `http.route` keeps the raw template (`/api/v1/legacy/products/:id`). A request that matched no route prints the bare `REDACTED`. Each listener logs one INFO line at startup: `[server.paths] inbound paths render from the matched route template rule=masked_route_template listener=application token=REDACTED unmatched=REDACTED`.
- **Framework WARN and ERROR lines carry the request's correlation (C73.30–C73.32).** `Panic recovered`, `unhandled error`, `[server.tenant]`, `[server.ip_preguard]` and the forwarded-client-cert WARNs carry `http.route`, `request_id`, `correlation_id` (the same value, which the response returns as `X-Request-ID`) and, under a valid span context, `trace_id`/`span_id`. The forwarded-client-cert WARNs now print the forwarded client as `client=` and the TCP peer as `peer=`.
- **An escalated request keeps its access line (C73.33).** A WARN or ERROR logged through the request context (`logger.WithContext(ctx.RequestContext())`), or `HandlerContext.EscalateSeverity`, used to drop the request's access line. Now it raises it: a 200 whose handler logged a WARN writes `level=warn result_code=WARN`. The JOSE failure line is no longer bound to the request context, so a plaintext POST to `/api/v1/tokens` writes its `jose: operation failed` ERROR and an access line with `http.response.status_code=415 level=warn`. Budget for one access line per non-probe request.

**What to repoint:** a Grafana panel, LogQL query or alert keyed on a concrete `url.path` (`/api/v1/products/<uuid>`) now matches nothing. Key it on `http.route`, which is low-cardinality and the same on the access line and the span. Nothing in this repository's dashboards or k6 scripts reads `url.path`. When an incident needs the concrete path, read it at the edge (load balancer or WAF logs). A consumer line is not touched: a handler that logs `Request().URL.Path` itself still prints it. **App lines join on `correlation_id` (C75.24, v0.75.0).** A line written through `logger.WithContext` gets the request's `correlation_id` and `action_id`, equal to its access line's, so the logproof WARN handler copies no id by hand. It has no `request_id`: that key stays on framework lines.

**Rate limiting is keyed per client IP (C73.20).** The global limiter and `server.RateLimit` key every request on the client IP, a resolved tenant included. This demo runs single-tenant, so nothing changes here: every request was already keyed on the IP, and `app.rate.limit` (2000 in [config.development.yaml](../config.development.yaml)) is per address. In multi-tenant mode, every tenant behind one NAT or gateway now shares one budget.

**Trace ids need the export on.** `config.development.yaml` leaves the OTLP export off, so no request has a valid span context and `trace_id`/`span_id` are absent from these lines by design. Boot with the `OBSERVABILITY_*` variables in the [Runtime Tour](CODE_TOUR.md#runtime-tour-15-20-minutes) to see them.

**A panic's access line records the 500 (C73.37).** A panicking request writes three ERROR lines: the access line (`http.response.status_code=500 level=error result_code=ERROR`, with the recovered error in `error`), `Panic recovered` and `unhandled error`. They share one `request_id`, so count requests on the access line.

**Proof:**
- `go test ./internal/modules/logproof/...` boots a real server on a loopback port with the logproof routes, captures its JSON log and asserts the `[server.paths]` line, the masked `url.path`, both escalated access lines, the `Panic recovered` correlation and the bare `REDACTED` for an unmatched path. It needs no infrastructure, so CI runs it.
- `make log-correlation-demo` runs [scripts/log-correlation-demo.sh](../scripts/log-correlation-demo.sh). It boots its **own** app instance on `APP_PORT` (default 18090) with `LOG_OUTPUT_FORMAT=json`, `LOG_LEVEL=info` and `CUSTOM_LOGPROOF_ENABLED=true` (the logproof routes' opt-in), logs to a file, and asserts each behavior with `jq`: the legacy product route and an unmatched path print masked paths, the logproof WARN and escalate routes write `level=warn result_code=WARN` access lines, the panic route's `Panic recovered` carries the template and `correlation_id` equal to the response's `X-Request-ID` and its access line reads 500 at `level=error`, the JOSE plaintext POST writes a 415 access line at `level=warn`, and no path value reaches the log. Each check prints PASS or FAIL. It needs `make docker-up`, `make migrate` and `make generate-keys`, refuses a busy port, and stops the instance on exit. See [wiki/LOG_CORRELATION_DEMO.md](LOG_CORRELATION_DEMO.md).

**Reference:** framework `wiki/migrations.md` entries C73.20, C73.29–C73.33 and C73.37, and ADR-167.

## WebSocket Routes (live alerts)

The alerts module ([internal/modules/alerts/](../internal/modules/alerts/)) sends alerts to phones over `websocket.Handle` (ADR-203). A phone keeps one connection open; an alert is a row in `device_alert` until the phone acknowledges it.

```go
func (h *Handler) RegisterRoutes(hr *server.HandlerRegistry, r server.RouteRegistrar) {
    websocket.Handle(hr, r, "/devices/:deviceId/live", websocket.Options{PollInterval: 2 * time.Second}, h.open)
}
```

- **`open` runs before the upgrade.** An unknown device gets a plain 403. It copies the device ID out of the `HandlerContext`, which is reused afterwards. The ID proves nothing: authenticate here in a real service.
- **`Poll` reads the database, so replicas need no channel between them.** The POST only writes a row; whichever replica holds the connection finds it within the poll interval. An alert for a phone that is offline waits. The cost is one query per connection per interval.
- **Sending is not delivery.** The session remembers what it sent on this connection, so a poll does not repeat it. A new connection starts empty and gets every unacknowledged alert again, so the client must ignore an ID it already shows.
- **At most 50 unacknowledged alerts.** `Poll` reads the 50 oldest, so a device that holds 50 without acknowledging gets nothing newer, on this connection or the next, until it acknowledges one.
- **Two kinds of error.** A message the phone got wrong gets an `error` reply and a nil error. A failed database call returns the error: the framework logs it and keeps the connection open, the next `Poll` is the retry, and the phone repeats its `ack` until it sees `acked`. The native phone repeats it every 2 seconds; the page keeps the alert on screen, to be tapped again.
- **`websocket.ErrClose` ends the connection** after the returned texts are sent, with code 1000.
- **Each call borrows its own database handle** through its `ctx`. The module keeps the `deps.DB` accessor, never a connection.
- **One device, several connections.** Each gets the pending alerts until one of them acknowledges.
- **Tests that build the route table need a real registrar.** `websocket.Handle` panics on a fake `RouteRegistrar`; use `server.New(cfg, log).ModuleGroup()`, as [route_policy_test.go](../cmd/api/route_policy_test.go) does.

**The dummy phone** comes in two forms. [cmd/phone-demo](../cmd/phone-demo/main.go) is a native client: it acknowledges, reconnects after a random wait, and opens many connections with `-phones 1000`. `/api/v1/phone` is the same thing as a page, in development only. The app serves the page itself because a WebSocket from another origin's page is refused.

**Proof:** `make live-alerts-demo` ([scripts/live-alerts-demo.sh](../scripts/live-alerts-demo.sh)) boots its own app on `APP_PORT` (default 18092) with a limit of 8 connections, and checks refusals (403, 426), delivery, redelivery after a reconnect, the error reply, close codes 1000 and 1009, the 503 at the limit, 1001 spread over at least a second of the shutdown, and reconnection to the next instance.

**Reference:** framework `wiki/websocket.md` and ADR-203.

## Tenant-Owned Route Families (separate multi-tenant binary)

The demo's main app is single-tenant, so the HTTP tenant features go-bricks offers only with `multitenant.enabled` live in a second binary, [cmd/tenant-family-demo](../cmd/tenant-family-demo/main.go). It loads one module, [internal/modules/partnerportal/](../internal/modules/partnerportal/), from its own standalone config, [cmd/tenant-family-demo/config.yaml](../cmd/tenant-family-demo/config.yaml): three static tenants (`acme`, `globex`, `initech`), a composite resolver ordered `[path, header]`, and `auth.jwt` set to the in-process issuer's defaults. `cmd/api` neither loads the module nor reads that file.

```go
// A tenant-owned route family skips the app-wide tenant seat and resolves its own
// tenant per request: Authenticate, then Tenant, then the grammar check, then the handler.
family := server.TenantOwnedGroup(r, "/partner/v2", server.TenantPolicy{
    Authenticate: []server.MiddlewareFunc{auth.Middleware(verifier)},
    Tenant:       heldTenantClaim("tenant", config.NewTenantStore(deps.Config)),
    // Deny unset: DenyBodyless answers every client fault with no body.
})
server.GET(hr, family, "/whoami", whoami(SourceClaim))
```

- **The family owns its prefix (ADR-164).** Every route at or below `/api/v1/partner/v2` must be registered through the family. A route there on the plain registrar is trespass and fails startup with an error matching `server.ErrDuplicateRoute` (`inside a tenant-owned route family`). A module that returns `GlobalMiddleware()` beside a family fails startup with `server.ErrTenantFamilyWithGlobalMiddleware`, because global middleware runs before the family has a tenant. A family under `/_sys` is refused as a framework route root.
- **Faults are bodyless.** No token answers 401 with `WWW-Authenticate: Bearer realm="https://issuer.test/"`; a token whose `tenant` claim is missing, outside the grammar or unheld answers 403 with an empty body. `X-Tenant-ID` is never read on a family route.
- **An unheld tenant answers 403, by the module's choice.** Since v0.73.0 the framework refuses a tenant the store does not hold in a family itself (ADR-172), with a bodyless 400. `heldTenantClaim` runs first and keeps the documented 403; the framework's check stays behind it as a backstop. `heldTenantClaim` passes TenantClaim's own errors through unchanged and returns an error wrapping `multitenant.ErrTenantResolutionFailed`, without the id, when `config.NewTenantStore(deps.Config).HasTenant` says no. `ModuleDeps` carries no tenant store, so the module builds the same config-backed store the framework builds.
- **Path tenants must be held (ADR-170); header tenants need only the grammar.** `GET /api/v1/t/:tenant/whoami` reads segment 4 of the raw path (base included, `path.prefix: /api/v1/t`). Startup logs `[server.tenant] a tenant read from the request path is written only when the tenant store holds it (ADR-170) store=*config.TenantStore tenants=3`, and `/t/ghost/whoami` answers 400 `Invalid tenant`. Path first means `/t/acme/whoami` with `X-Tenant-ID: globex` serves `acme`. On `GET /api/v1/tenants/whoami` the header decides, and an unknown well-formed `X-Tenant-ID: ghost` answers **200 with tenant `ghost`**: the framework checks a header tenant against the grammar `^[a-z0-9-]{1,64}$` only. The demo shows this as it is. That admitted id is the request's tenant, so its access line carries `tenant=ghost`; only the `[server.tenant]` rejection lines never name it.
- **A refused seat tenant is 400 with one correlated WARN (ADR-161).** `[server.tenant] request rejected: invalid tenant method="GET" path="/api/v1/t/REDACTED/whoami" client="127.0.0.1" status=400 reason="unknown tenant"`, carrying `http.route`, `request_id` and `correlation_id` (equal to `X-Request-ID`). A missing or malformed header gives `reason="resolver error"`. The path is masked and the id never appears.
- **Tokens come from a simulator.** `POST /api/v1/__sim/partner-token` (`{"tenant":"acme"}` or `{"omitTenant":true}`) mints a JWT with go-bricks `auth/testing`'s issuer, whose RSA key is generated per process; the verifier trusts only that key. It sits outside the family, behind the seat (send `X-Tenant-ID`), carries the `"simulator"` tag, and is registered only in development, since it hands out credentials the family trusts. The family is development-only too, because its verifier trusts nothing but that test issuer: with any other `APP_ENV` the module builds neither issuer nor verifier, registers only the seat's header and path routes, and logs one INFO that the family needs a real JWKS resolver.
- **Same simulator veto as `cmd/api`.** Both binaries install `routepolicy.RequireTaggedSimulators` from [internal/routepolicy](../internal/routepolicy/policy.go).
- **Config loading.** The binary's `ConfigLoader` reads the one YAML file, applies exactly four environment variables (`SERVER_PORT`, `LOG_LEVEL`, `LOG_OUTPUT_FORMAT`, `APP_ENV`), then runs `config.LoadFromMap` and `config.Validate`. With static tenants the framework refuses a root `database` or `messaging` block; each tenant's `database` block is mandatory but never dialed, since no handler touches a database.

**Proof:**
- `go test ./internal/modules/partnerportal/ ./cmd/tenant-family-demo/` runs the family policy through `TenantPolicy.ResolveForTest` with real tokens (acme, ghost, missing claim, bad grammar, no token), checks that a single-tenant or nil-config `Init` registers nothing and that outside development only the seat's two routes register, and boots the binary's App in-process up to the route-table hook: the table passes the simulator policy, trespass fails with `server.ErrDuplicateRoute`, global middleware fails with `server.ErrTenantFamilyWithGlobalMiddleware`, and an `APP_ENV=production` boot holds neither the token simulator nor the family. No listener opens.
- `make tenant-family-demo` builds `bin/tenant-family-demo` and runs [scripts/tenant-family-demo.sh](../scripts/tenant-family-demo.sh) against its own instance on `APP_PORT` (default 18091), asserting every behavior above from responses and the JSON log. It needs **no infrastructure** (no docker, migrations or keys), refuses a busy port, and stops the instance on exit. See [wiki/TENANT_FAMILY_DEMO.md](TENANT_FAMILY_DEMO.md).

**Reference:** framework ADR-161 (invalid tenant 400), ADR-164 (tenant-owned route families), ADR-170 (path-provenance existence check), and the tenant-ID grammar in `multitenant.ValidateTenantID`.
