# Kleister API — Specification

Status: draft · Audience: maintainers and contributors

This document defines the goals, scope and architecture of Kleister API. It
describes the target design; where the current code differs, this document wins
and the code is expected to converge.

Normative words (MUST, SHOULD, MAY) follow RFC 2119.

---

## 1. Purpose

Kleister is a **management server for generating Minecraft mod packs**. Teams
curate mods, compose them into packs, pin them to game, loader and build
versions, and have Kleister generate the resulting pack builds, manifests and
downloadable artifacts for launchers and tooling. Around that core it manages
users, groups and who may see or change what.

Core workflow: define a pack → select mods and versions (from upstream sources
or uploads) → resolve against a game/loader version → generate a build (async
job) → publish the manifest and artifacts.

Kleister API is the server component. It ships as **one self-contained binary**
that serves the REST API and the web UI.

### 1.1 Goals

1. **Single binary, zero-dependency start.** A fresh download MUST run with no
   external service: embedded database (SQLite), authorization, identity
   provider, job queue and local file storage.
2. **Scale out by swapping, not rewriting.** Every embedded component has an
   external equivalent selected purely by configuration, giving a path to
   multiple replicas and high availability.
3. **Do not own security-critical primitives.** Interactive authentication is
   delegated to an OIDC provider. Authorization is delegated to OpenFGA.
   Kleister implements neither passwords nor a policy engine. Machine access
   uses access tokens bound to an existing identity.
4. **Contract first.** `openapi/v1.yaml` is the source of truth. Server stubs,
   the frontend client and all language SDKs derive from it.
5. **Operable by default.** Health endpoints, Prometheus metrics, structured
   logs, Helm chart and local development daemons ship with the project.
6. **Multilingual.** English and German are supported in both frontend and
   backend from day one; adding a language is a catalog change.

### 1.2 Non-goals

- Implementing local username/password authentication, MFA, password reset or
  session management for credentials.
- Implementing a custom authorization engine or role table.
- Hosting the CLI or language SDKs in this repository.
- Being a launcher or a Minecraft server runtime; Kleister generates and serves
  packs, other tools install and run them.
- Multi-region active/active replication.

---

## 2. Repository boundaries

| Concern                                  | Location               |
| ---------------------------------------- | ---------------------- |
| Server, API contract, web UI, Helm chart | this repository        |
| Command line client                      | dedicated repository   |
| Language SDKs (Go, TypeScript, …)        | dedicated repositories |

SDKs and the CLI are generated from, or written against, `openapi/v1.yaml`.
Breaking changes to the contract MUST be versioned (`/api/v2`), and the contract
MUST be validated in CI. This repository only publishes the spec and the
generated TypeScript client used by the embedded frontend.

---

## 3. Architecture overview

```text
                       ┌───────────────────────── kleister-api (one binary) ─────────────────────────┐
 Browser ── HTTPS ───► │  router (chi) ─ middleware: rate limit · authn · i18n · logging · metrics   │
 CLI / SDKs ─────────► │      │                                                                      │
                       │      ├─ REST handlers (generated from OpenAPI) ─► services ─► store (bun)   │ ──► SQL database
                       │      ├─ embedded Vue SPA (static assets)                                    │
                       │      ├─ SCIM 2.0 pre-provisioning                                           │
                       │      └─ job workers ◄──────────────────────────── queue ────────────────────┤ ──► NATS
                       │                                                                             │
                       │  embedded, replaceable:  OpenFGA · Dex · queue · upload driver              │ ──► Object storage
                       └──────────────────────────────────────────────────────────────────────────────┘
```

Layering rules:

- **Handlers** are thin: decode, validate, authenticate, authorize, delegate,
  encode. No business logic and no SQL.
- **Services** hold domain logic and are the only layer that enqueues jobs or
  writes authorization tuples.
- **Store** wraps bun and is the only layer touching SQL. Methods take
  `context.Context` first.
- **Model** structs are plain, bun/json tagged, with ULID string IDs.
- Embedded components are reached only through **interfaces** (authorizer,
  queue, uploader, identity). Embedded and external implementations are
  interchangeable behind the same interface.

---

## 4. Components

### 4.1 Database

- Drivers: SQLite (default, embedded), MySQL/MariaDB, PostgreSQL.
- Schema changes are timestamped Go migrations in `pkg/migrations/`. With
  `database.migrate=true` (default) the server applies them at start **under a
  database lock**; with `false` it never writes the schema, it waits (about two
  minutes, logging the number pending) until `<binary> database migrate` has
  applied them and fails naming that command when the time is over. The same
  switch covers the datastore of the embedded authorization engine, which
  `database migrate` prepares together with its store and model.
  `database.migrate=true` with `server.replicas > 1` is a configuration error.
- Defaults: `database.driver=sqlite3` (pure Go, WAL, single writer),
  `database.name=storage/kleister.sqlite3`. All timestamps are UTC.
- SQLite is for single-replica deployments only; the startup validation of §5
  refuses it with more than one replica. Migrations MUST work on all three
  engines and are tested against each in CI.

### 4.2 Authentication

Kleister has no local credentials: no password hashing, no login form, no reset
flow, no MFA. A user is whoever an OIDC provider says they are. Ways in:

| Way           | For                   | Mechanism                                                                                                                                                                                    |
| ------------- | --------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Browser login | humans                | OIDC authorization code flow with PKCE, performed by the SPA as the public client `web` against the issuer; the SPA sends the token it gets as bearer token, there is no session of Kleister |
| Access token  | CLI, SDKs, automation | Opaque tokens issued by Kleister, bound to a user                                                                                                                                            |
| SCIM bearer   | the IdP provisioning  | Static secret `scim.token`                                                                                                                                                                   |

The local admin password and the local login are **removed**; the first admin is
a local Dex user created from `admin.*` or designated by subject, e-mail or IdP
group (§4.3).

#### OIDC and `pkg/authn`

`pkg/authn` is **kept** as the single relying-party layer, narrowed to what an
OIDC issuer needs: discovery, the code + PKCE flow, ID token validation and
claim → user mapping.

- Driver types retained: generic **`oidc`** (Keycloak, Authentik, Kanidm,
  Zitadel, an external Dex, …) and native **`entraid`** (v2.0 issuer, tenant or
  `common`, `oid`, group-overage handling in its own claim mapper).
- The **embedded Dex** is registered as just another `oidc` provider pointing at
  its in-process issuer; `pkg/authn` does not special-case it. Anything Dex can
  federate (GitHub, GitLab, Gitea, Google, LDAP, SAML, …) is a **Dex
  connector**, not Kleister code.
- The direct OAuth2 drivers in `pkg/authn` (`github`, `gitea`, `gitlab`,
  `google`) are **deprecated and removed** once embedded Dex ships: they
  duplicate Dex connectors and scrape non-OIDC user-info endpoints. A migration
  note maps each old provider block to the equivalent Dex connector.
- Several providers may be active at once (embedded Dex plus Entra ID); the
  login page lists them. `auth.config` is the providers file for external
  issuers.

#### Embedded Dex (`auth.dex`)

Dex is **embedded as a Go library** (`github.com/dexidp/dex/server`), not as a
sidecar or child process.

- **Mount point:** `{server.root}/dex` on the main listener, issuer
  `{server.host}/dex`, no extra port. Kleister registers itself as a static
  client (`auth.dex.client.secret`, generated if empty).
- **Configuration:** Kleister's `auth.dex.*` settings, and a file of plain Dex
  connector definitions (`auth.dex.connectors`), are translated into Dex's
  `server.Config`; the whole connector catalogue is available without Kleister
  code. Secrets accept `file://` and `base64://`.
- **Storage:** Dex keeps clients, refresh tokens, sessions and signing keys in
  the **same database** as Kleister, always. `pkg/authn/dex/store` implements
  Dex's whole `storage.Storage` interface on bun for SQLite, PostgreSQL and
  MariaDB, on one table `dex_objects` (kind, id, JSON data, expiry, version)
  that a normal migration creates. It needs no driver of its own and no CGO, so
  the static `CGO_ENABLED=0` binary supports every database. Updates compare a
  version and run again when they lost against a concurrent one. Signing keys
  rotate and are shared across replicas through that table. Dex's conformance
  suite (`storage/conformance`) runs against the store on SQLite, PostgreSQL and
  MariaDB; a Dex update that changes the `Storage` interface breaks the build on
  purpose and the suite must pass again before it is merged.
- **Bootstrap:** with no connector configured, a static password connector
  (`auth.dex.static_users`) runs **only** with `auth.dex.development: true` or
  when explicitly enabled, with a loud warning. Production configures a real
  connector. Branding of the login pages is fixed by the project and has no
  settings: the product name, the logo and the favicon are embedded in the
  binary (`pkg/authn/dex/web.go`, `pkg/authn/dex/brand/`, vector drawings of the
  project mark) and served from the Dex mount at `theme/logo.svg` and
  `theme/favicon.svg`. The lifetime of a session is the one of Dex:
  `auth.dex.expiry.id_tokens` (`24h`, the token the SPA sends),
  `auth.dex.expiry.refresh_idle` (`168h`, a refresh token unused for that long
  ends the session) and `auth.dex.expiry.refresh_absolute` (`720h`, the longest
  a session lives). They apply to the embedded Dex only, an external issuer has
  its own.
- **Replacing Dex:** `auth.mode` is `embedded` (default) or `external`
  (providers from `auth.config`: Keycloak, Authentik, Kanidm, Entra ID, Okta, an
  external Dex, …). Both may be combined.

**How users get into Kleister in embedded mode.** With `auth.dex.local_users`
(default `true`) Dex's built-in password connector (`enablePasswordDB`) holds
the **credentials and does the authentication** for local users; Kleister
manages those entries through Dex's own API **in process** (no gRPC listener)
and keeps only the user record (profile, `active`, groups, tuples, tokens).
Connector users keep their identity upstream and reach Kleister as claims or
SCIM records. The full split, the linking rules and the lifecycle are in the
baseline of the configuration reference (**Users and Dex**).

#### Access tokens

- Created by a signed-in user (UI, API, CLI), shown once, stored as a SHA-256
  hash, prefix `klt_` plus a checksum for secret scanning; accepted as
  `Authorization: Bearer klt_…` or in the `X-API-Key` header.
- **Headless bootstrap.** `kleister-api token create` writes a personal access
  token for a user straight into the database, it works while the server runs
  and uses the same service layer as the API. `--user` (default: the bootstrap
  admin `admin.username`), `--name`, `--scope read|write` (default `write`) and
  `--expires` (capped by `auth.token.max_lifetime`). Stdout is the token and
  nothing else, notes and logs go to stderr and the token is never logged, so
  scripts capture it:
  `export TF_HTTP_PASSWORD=$(kleister-api token create --name terraform)`.
  `token list` and `token revoke <id>` manage them. Service account operations
  are session only, a token cannot create service accounts.
- The contract has exactly two security schemes, `Header` (apiKey, `X-API-Key`)
  and `Bearer` (http bearer). Both carry either an OIDC token of the configured
  issuer or an access token and the authentication function tells them apart by
  the `klt_` prefix: an access token is looked up by its hash and never counts
  as a session, anything else is verified as an OIDC token (discovery, signature
  by the keys of the issuer, `iss`, `aud`, `exp`, `nbf`, algorithm allow-list)
  and counts as a session. There is no basic scheme: a password cannot be
  checked here, it belongs to Dex or the external issuer.
- Properties: name, optional expiry, optional **scopes** (a subset of the
  owner's permissions), `last_used_at`, revocable.
- Effective permissions are the **intersection** of token scope and the owner's
  OpenFGA permissions; a token can narrow, never widen. Deactivating or deleting
  a user (also via SCIM) revokes all of their tokens immediately.
- A token cannot create tokens or manage service accounts (`403`). Service
  accounts are users of kind `service`, without an IdP identity and without a
  password, authorized exactly like a user; platform admins manage them under
  `/service-accounts` and their tokens under `/service-accounts/{id}/tokens`.
  Group ownership of service accounts is not implemented.
- Format `klt_<kind>_<random><checksum>`: kind `pat` (personal) or `sat`
  (service account), 32 random characters and a 6 character CRC32 checksum in
  base62 that is verified before the database is asked. Scopes are `read` (only
  `GET`, `HEAD`, `OPTIONS`) and `write`. The lifetime is bounded by
  `auth.token.max_lifetime` (default `8760h`), which is also the default when no
  expiry is given. The owner is checked live on every use: an inactive, deleted
  or kind-changed owner makes the token invalid, and deactivating an owner
  revokes its tokens. `last_used_at` is written at most once a minute. Every
  refusal answers `401` without telling why. A user lists, creates and revokes
  their own tokens under `/profile/tokens`; the former never-expiring
  `GET /profile/token` is gone.
- OIDC access/ID tokens MAY also be accepted as bearer credentials (JWKS
  validated, `iss`/`aud`/`exp`/`nbf`, algorithm allow-list) for SSO-native
  clients. The two kinds are told apart by the `klt_` prefix.

#### SCIM provisioning

SCIM 2.0 (`pkg/scim`, endpoint `/scim/v2`, `scim.enabled`, static bearer secret
`scim.token`) is the **pre-provisioning** path: the IdP creates, updates and
deactivates users and groups before anyone logs in. It is exempt from user
authentication and has its own rate limit class.

- SCIM creates **pending** users (`externalId`, `userName`, e-mail, `active`,
  group membership). At first OIDC sign-in the login is matched to a pending
  user by the ordered rule list `auth.link_by` (default `sub,email` for external
  issuers, `email` through embedded Dex): `sub` compares `externalId` with the
  token `sub` (`oid` for Entra); `email` requires `email_verified` and an issuer
  flagged `trusted_email`; `username` compares `userName` with
  `preferred_username`/UPN.
- Group create/update/membership changes write OpenFGA tuples through the same
  code path as the API, so group-based access works before anybody logs in.
- Deactivation (`active=false` or DELETE) revokes tokens and sessions, removes
  membership tuples and keeps the row for audit (soft delete).
- `auth.provision`: `allow` (default, create users at first login) or
  `require-preprovisioned` (refuse unknown users, SCIM becomes mandatory).
- Profile fields are refreshed from claims at sign-in; e-mail is not an
  identifier after linking. A group has a `source` (`scim`, `claim`, `local`)
  and each source manages only its own groups.

### 4.3 Authorization — OpenFGA

All access decisions are OpenFGA relationship checks.

- **Default: embedded OpenFGA**, imported as a Go library and run in process (no
  child process, no public listener), selected by `authz.mode`:

  | `authz.mode`         | Behaviour                                                                                                                                                                                                                                                 |
  | -------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `embedded` (default) | in process; the datastore is set by `authz.driver` (`sqlite3`, `postgres`, `mysql`, `mariadb`) and connection keys mirroring `database.*`; empty means the main database, SQLite its own file `storage/authz.sqlite3` (MariaDB needs the patch set below) |
  | `external`           | gRPC/HTTP to a separate OpenFGA (`authz.api`, `authz.store`, `authz.token`, `authz.tls.*`)                                                                                                                                                                |

  By default the embedded datastore uses the same engine and server as the
  application database, in a separate database or schema name where the engine
  supports it; SQLite always uses a separate file. Everything sits behind the
  `authz.Checker` interface.

- **Model.** Types cover at least `user`, `group`, `mod`, `pack`, `version` and
  their relations (`owner`, `editor`, `viewer`, plus platform `admin`). It is
  versioned in the repository, applied on startup (a new immutable model version
  is written and recorded) and tested with OpenFGA's model tests.
- **Enforcement.** Every OpenAPI operation declares `x-authz`; one function
  enforces it and fails closed: a relation the user lacks answers `404` like a
  missing record (platform rules answer `403`), `503` when a check cannot be
  decided (OpenFGA unreachable, for every rule kind including `also`; it is
  logged and counted in `<namespace>_authz_check_errors_total{relation}`), never
  an implicit allow. The same document routes: the handlers are registered from
  the generated server interface, `Authorize` finds the rule of the matched
  operation, loads the records of the path into the request context (`404` when
  one is missing) and checks it, so there is no second, hand-written route tree.
  The rules are `{relation, object: "<type>:{path_param}"}`, optional `also`
  (all must hold), `{object: "platform:kleister", relation: admin}` (platform
  admins, the admin flag of the user), `{authenticated: true}`,
  `{authenticated: true, list: <type>}` and `{public: true}` (with
  `security: []`); a test fails for an operation without one. `session: true`
  marks an operation that hands out or manages credentials (token management and
  service accounts): an access token is refused there with `403`. One order, in
  this sequence: authenticate (401), the `session` rule (403 for an access
  token), the read scope of a token (403), refuse a non-admin on a platform
  object (403, before anything is loaded), load the records of the path through
  the loader (404; a path may name a record by slug or id, relations are asked
  for the id through `Identify`), then the relation checks with `also` (404 when
  denied, 503 when the backend cannot decide). The rules are validated strictly
  at start and all problems are listed: unknown keys, object types and relations
  the model does not have, path parameters the path lacks, a security that does
  not match `public`. Paths accept the id or the slug of a record (the username
  for users and service accounts, the name for game versions and builds): a
  value with the shape of an ULID is an id first and a slug when no record has
  it, anything else is a slug. The shared resolver (`authorize_resolve.go`) does
  this for every type through a lookup and hands the record id to the relation
  checks. A user route (`/users/{user_id}`) only addresses people; a service
  account id there answers 404, service accounts are reached through
  `/service-accounts`. Identifiers of every table are 26 character ULIDs. The
  router returns an error when the contract cannot be loaded and the start
  command exits through `common.Fail`. `kleister-api routes` prints them
  (`--format table|json`). Lists use `ListObjects`/`BatchCheck`, not per-row SQL
  filters, and stay correct with pagination.
- **Tuples are derived data.** They are written by the service layer in the same
  logical step as the domain change (transactional outbox, synchronous write
  with outbox fallback where the user must see the effect immediately). Group
  membership from the IdP is reconciled into tuples at login/SCIM time.
  `kleister-api authz rebuild` recomputes all tuples from the database and is
  idempotent and safe while serving.
- **Consistency.** `HIGHER_CONSISTENCY` right after a share/membership change,
  `MINIMIZE_LATENCY` otherwise.
- **Bootstrap and platform admins.** `admin.subjects`, `admin.emails` and
  `admin.groups` designate platform admins (tuples on `platform:main`); there is
  the bootstrap admin is a local Dex user created from `admin.*`
  (`admin.password_policy`); its password lives in Dex.
- **MariaDB.** Upstream OpenFGA's MySQL migrations fail on MariaDB. Policy:
  embedded OpenFGA on MariaDB is **supported only with the patch set**; SQLite
  and PostgreSQL are the reference datastores. The fix is carried as a list of
  statement replacements in `pkg/authz/migrations.go` (`mysqlPatches`). At start
  the embedded engine takes the MySQL migrations that the pinned OpenFGA module
  embeds, applies the list in memory and runs the result with the same tool and
  version table, without a fork, a `replace` or copied SQL. A statement that is
  not found exactly once is an error, so CI fails when a patch stops applying.
  Every patch links its upstream issue/PR and is dropped as soon as a release
  contains the fix. If patching proves too costly, the fallback is an embedded
  datastore on SQLite or PostgreSQL. CI runs the embedded tests against SQLite,
  PostgreSQL and MariaDB (`task be:test:authz DRIVER=…`). An external OpenFGA on
  MariaDB is the operator's responsibility.

### 4.4 Job queue

Asynchronous work (metadata sync from upstream mod/loader sources, build and
manifest generation, hash and scan of uploads, cleanup, webhook delivery, SCIM
propagation) runs on a queue.

**Durability and delivery.** Work is carried by a durable queue (NATS JetStream
work-queue streams), not by polling database rows. Three layers:

| Layer                      | Holds                                                                                                        | Technology                                               |
| -------------------------- | ------------------------------------------------------------------------------------------------------------ | -------------------------------------------------------- |
| **Queue** (durable)        | Jobs: name, small versioned payload, delay, unique key, delivery count, dead letters                         | JetStream streams with ack, redelivery and `max_deliver` |
| **Outbox** (database)      | Work that must commit atomically with a domain change, such as authorization tuple writes and deprovisioning | small table `outbox`, drained by a relay                 |
| **Broker** (plain pub/sub) | Wake-ups, cancellation requests, cache invalidation, presence and live fan-out, at-most-once                 | core NATS                                                |

- **Enqueue.** A handler publishes directly when no atomicity is needed.
  Otherwise it writes an `outbox` row in the same transaction as the domain
  change; a relay publishes it after commit with the outbox id as the
  de-duplication key (`Nats-Msg-Id`) and deletes the row once the queue has
  acknowledged it. Rows live for seconds, so the table stays tiny and jobs add
  no claim, heartbeat or retention churn to the database. This matters most on
  SQLite, where the single writer is shared with document persistence.
- **Consume.** Workers use pull consumers. The ack wait is the lease, a failure
  is retried with backoff and jitter until `max_deliver` is reached, then the
  message goes to the dead letter queue (below). **Handlers must be
  idempotent.**
- **Dead letters.** A job that fails on its last delivery, or whose handler
  returns `queue.Permanent(err)`, is published to the stream `JOBS_DLQ` (subject
  `dlq.<queue>`, kept for `queue.dlq_max_age`, default `720h`) with the original
  payload and the headers `Dlq-Queue`, `Dlq-Error` (shortened to one line, never
  a payload), `Dlq-Reason`, `Dlq-Attempts`, `Dlq-Failed-At`, `Dlq-Msg-Id` (id of
  the original enqueue) and `traceparent`, and then terminated. A job whose
  worker died on it never reports an error: the server's `MAX_DELIVERIES`
  advisory of the stream moves it with the reason "exhausted its delivery
  attempts without a result". The stream sequence is the message id of the
  letter, so both paths never leave two. Platform admins work the queue through
  `GET /admin/dead-letters`, `POST /admin/dead-letters/{sequence}/retry`
  (enqueues a new job, then removes the letter) and
  `DELETE /admin/dead-letters/{sequence}` (discard), in the web UI under
  Administration, Dead letters, all through the running server: there is no
  direct access to the broker. The list walks the stream by sequence and reads
  the page only (sort `failed_at` or `sequence`, the default, newest first with
  `order=desc`); a sort by `queue` or `attempts` loads at most the newest 5000
  letters into memory. The API never returns payloads: queue, error, reason,
  attempts, `failed_at`, `trace_id`, size. Metrics:
  `<namespace>_job_dead_letters` (gauge, read at scrape) and
  `<namespace>_job_dead_letters_total{queue}`.
- **Schedules** fire once across replicas: each tick creates the key
  `(schedule, fire_time)` in a JetStream KV bucket (or a unique outbox row) and
  only the winner enqueues the job. No leader election.
- **Reconcile.** Derived state can always be recomputed (`authz rebuild`,
  cleanup scans), so a lost job heals instead of corrupting data.

Drivers:

| `queue.driver`       | Where                                                                                              | Use                         |
| -------------------- | -------------------------------------------------------------------------------------------------- | --------------------------- |
| `embedded` (default) | JetStream inside the process, in-process connection, **no listener**, file store                   | single replica, development |
| `nats`               | external NATS cluster with JetStream (`queue.address`, credentials/token, TLS), replicated streams | multiple replicas, HA       |

**Runbook: dead letters.** Alert when the gauge stays above zero, for example
`<namespace>_job_dead_letters > 0` for 15 minutes. Open Administration, Dead
letters, read the error and follow the `trace_id` into the trace of the request
or job that enqueued it. Fix the cause first, then retry: a retried job is a new
job on its queue with the same payload and fails into the queue again if the
cause is still there. Discard what cannot succeed anymore. Letters older than
`queue.dlq_max_age` disappear.

There is no Redis queue driver: JetStream covers the embedded, the external and
the clustered setup, Redis is only used for rate limiting.

**State directory.** `queue.embedded.store` defaults to `file`: the embedded
server keeps its streams on the **local filesystem** at `queue.embedded.path`
(default `storage/queue`), never on object storage or an unlocked network share.
In the chart this is the same PersistentVolume as SQLite and local uploads, so
it costs no extra volume. `memory` is for tests and ephemeral setups: queued
jobs are lost on restart and the outbox and the reconcile jobs recover the state
that matters. The embedded queue is **refused with more than one replica**
because it only reaches its own process (`server.strict`). Redis and external
NATS need no directory on the application side.

- All drivers implement one interface and pass one shared conformance suite.
  Workers run in every replica or in dedicated `worker`-only processes of the
  same binary (`kleister-api server|worker|all`).
- Semantics: at-least-once delivery, **idempotent handlers**, bounded retries
  with exponential backoff and jitter, dead-letter state visible to admins,
  scheduled jobs with a unique key per fire time so a schedule fires once across
  replicas. Payloads are small, versioned and carry IDs, not blobs.

### 4.5 File storage

Uploads (mod files, pack assets, icons) go through one `upload` interface.

| Driver | Use                                                        |
| ------ | ---------------------------------------------------------- |
| `file` | Local filesystem; default; single replica or shared volume |
| `s3`   | AWS S3 or any S3-compatible store (RustFS, MinIO, Ceph, …) |

- Content-addressed keys (hash-based) with metadata in SQL.
- Direct client download via short-lived presigned URLs when the backend
  supports it; streamed through the server otherwise.
- Size limits and allowed types are configurable; hashing happens server-side.
- Multi-replica deployments MUST use `s3` (or a ReadWriteMany volume).

### 4.6 Rate limiting (optional)

`ratelimit.enabled` (default **false**).

- Token bucket per key; keys: access token id, user id, else client IP (from
  proxy headers only for `server.trusted_proxies`).
- Classes with their own limits: `auth` (login, callback; strictest, per IP),
  `read`, `write`, `upload`, `scim`. Health probes and metrics are never
  limited.
- Drivers (`ratelimit.driver`, `ratelimit.address` for Redis): `memory`
  (default, correct for one replica) and `redis` (shared, atomic script). An
  unreachable Redis follows `ratelimit.fail` (default `open`) with a warning and
  a metric.
- `429` with `Retry-After` and `RateLimit-Limit/-Remaining/-Reset` headers;
  metric `kleister_ratelimit_rejected_total{class}`. Operators who already limit
  at an ingress or gateway should leave it off.

### 4.7 Internationalization

Languages: **English (`en`, source and fallback) and German (`de`)**; adding a
language is a catalog change, no code change.

| Area        | Mechanism                                                                                                                                                                                      |
| ----------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Frontend    | `vue-i18n`, loaded from `frontend/i18n/locales/<lang>.json`; ICU-style plurals; `Intl` for dates and numbers; no hardcoded user-visible strings                                                |
| Backend     | gettext catalogs `locales/<lang>.po` embedded in the binary; used for API errors, validation messages, e-mails/notifications, server-rendered templates and the Dex login theme where possible |
| Negotiation | explicit user preference (`users.locale`, seeded from the IdP `locale` claim) → `Accept-Language` → `i18n.default` (`en`)                                                                      |
| Stability   | API error **codes**, enum values, audit event types and log messages are never translated; clients MUST NOT parse messages                                                                     |
| Storage     | the database holds neutral data; text is rendered at read time in the reader's locale; asynchronous mail jobs carry the recipient's locale                                                     |

CI enforces identical key sets, sorted keys and matching placeholders across
catalogs. Missing translations fall back to English, never to the key.
User-generated content (pack names, descriptions) is not translated.

**Translating the web interface.** The catalogs are
`frontend/i18n/locales/<lang>.json`, nested vue-i18n messages. `en.json` is
written in the repository with the code; every other language is translated on
[Hosted Weblate][weblate], which commits its changes back. The component there
has the file mask `frontend/i18n/locales/*.json`, the monolingual base file
`frontend/i18n/locales/en.json`, the format "JSON nested structure file" and a
JSON output with sorted keys and an indentation of two spaces, so that its
commits pass the check unchanged. `task fe:i18n:check` (`mise run i18n:check`,
part of `task fe:lint` and so of `task check` and CI) verifies the format, that
no language has a key the source lacks, placeholders, linked messages and plural
forms, that every key code uses exists and every key is used, and that a
translated view has no text left in its template; the views that are not
converted yet are only counted (`--strict` lists them). A language named in
`I18N_REQUIRE` (default `de`) must be complete, any other language may be in
progress and falls back to English text by text. `task fe:i18n:fix` sorts and
formats the files and never changes a text. A new language also needs its entry
in `frontend/i18n/index.ts` today.

**Translating the server.** The texts of the server are gettext catalogs in
`locales/`: `messages.pot` is the template, `<lang>.po` a language, both
embedded in the binary (`pkg/i18n` loads them, negotiates the language and
translates with plural forms). `task be:i18n:extract` scans the code for the
calls of the translator (`T`, `TC`, `N`, `NC` with literal texts) and for the
fixed texts of the API answers (`Message: ToPtr("…")` of a `Notification` in
`pkg/api/v1`, context `api`), writes the template and merges it into every
catalog: a new message is empty, a reworded one keeps its translation marked
fuzzy, a removed one is dropped. The template is deterministic (sorted, file
references without line numbers, no dates), so a stale one is a diff. The tool
is the Go program `hack/i18n`; `task be:i18n:check` (`I18N_REQUIRE=<lang,…>`
names the languages that must be complete) verifies that the template matches
the code and that placeholders and plural forms of the translations are right.
It is part of `task be:lint`, and German has to be complete by default.
**(partial)** The handlers do not translate their answers yet: the catalogs and
the package exist, the request language is not applied.

**Hosted Weblate.** One project with two components. The server: file format
"gettext PO file", file mask `locales/*.po`, template for new translations
`locales/messages.pot`; the template is updated in the repository only
(`task be:i18n:extract`), never by the service. The web interface: as described
above. `.weblate` configures `wlc`, the command line client, for the project.

### 4.8 Frontend

- Vue 3 (Composition API, `<script setup>`), Vite, TypeScript, Pinia, Vue
  Router, Tailwind, Reka UI; API access only through the generated client.
- Compiled assets are embedded in the binary via `embed`; served with SPA
  fallback, cache-busting hashed assets, and a strict CSP.
- Every frontend change ships with Vitest coverage (see `AGENTS.md`).
- Accessibility target: WCAG 2.1 AA for core flows.

### 4.9 API

- REST, JSON, versioned under `/api/v1`, defined in `openapi/v1.yaml`.
- Cursor or page-based pagination, filtering and sorting with uniform query
  parameters; RFC 9457 problem details for errors.
- Idempotency keys on create endpoints that trigger jobs.
- Public, unauthenticated read surface (e.g. published pack manifests) is
  explicit in the spec and cacheable (ETag / Cache-Control).

### 4.10 Observability

- `/healthz` (liveness) and `/readyz` (readiness report of DB, authz, queue and
  storage; it always answers 200 and names the failing dependencies in the body,
  so a short outage does not take every pod out of the Service).
- Prometheus metrics on a separate, optionally protected listener: HTTP, jobs,
  queue depth, authz checks, rate-limit rejections, DB pool.
- Structured `slog` logs with request and trace IDs; OpenTelemetry tracing MAY
  be enabled via config (`tracing.*`): spans for requests, database queries
  (placeholders only), authorization calls (no ids) and background jobs.
- Audit log of security-relevant mutations (membership, ownership, tokens, admin
  actions).

---

## 5. Deployment profiles

The same binary runs in every profile; only configuration changes.

| Concern        | `standalone` profile (default)                   | `ha` profile                                                                                         |
| -------------- | ------------------------------------------------ | ---------------------------------------------------------------------------------------------------- |
| Database       | SQLite file on a volume                          | PostgreSQL or MariaDB/MySQL                                                                          |
| Authentication | embedded Dex (`auth.mode=embedded`)              | embedded Dex on the shared database, or an external OIDC provider (Keycloak, Authentik, Entra ID, …) |
| Authorization  | embedded OpenFGA, SQLite (`authz.mode=embedded`) | embedded on the shared database, or external OpenFGA                                                 |
| Queue          | embedded JetStream, file store under `storage/`  | external NATS                                                                                        |
| Files          | local directory on a volume                      | S3 compatible object store (or an RWX volume)                                                        |
| Rate limit     | off / `memory`                                   | `redis`                                                                                              |
| Replicas       | 1                                                | N (+ optional worker-only)                                                                           |
| Volumes needed | one (`storage/`)                                 | none for the server                                                                                  |

Rules:

- Embedded components are enabled by the _absence_ of external settings;
  external settings take precedence.
- **Replica safety.** The server refuses to start, with one message per problem,
  when it is configured for more than one replica **and** uses a single-node
  component: `database.driver=sqlite3`, embedded OpenFGA on SQLite,
  `queue.driver=embedded`; `upload.driver=file` on a non-shared volume is a
  warning (it cannot be detected). The chart sets `server.replicas`
  (`KLEISTER_API_SERVER_REPLICAS`) because the replica count is not visible to
  the process.
- Other invalid combinations (missing secrets, Redis rate limiting without
  Redis, `auth.mode=external` without a provider) fail the same way.
- Server roles (`server`, `worker`, `all`) can be selected so API and workers
  scale independently.
- **Quick start:** `kleister-api server` with only
  `KLEISTER_API_AUTH_SESSION_SECRET`, `KLEISTER_API_ENCRYPT_PASSPHRASE` and
  `KLEISTER_API_SERVER_HOST` serves the UI, API, Dex, OpenFGA and the queue,
  with SQLite and files under `storage/`.

### 5.1 Helm chart

A Helm chart in `chart/` is a first-class deliverable:

- Deployment/StatefulSet for the binary, Service, Ingress/Gateway API route,
  ServiceAccount, PodDisruptionBudget, HPA, NetworkPolicy, ServiceMonitor.
- Values map one to one to the configuration of §7 and mirror the profile table:
  `database.*`, `auth.mode`, `authz.mode`, `queue.driver`, `upload.driver`,
  `ratelimit.*`, `scim.*`, `replicas`, `persistence.*` (one PVC in the
  `standalone` profile, none in `ha`). PostgreSQL, NATS, Redis and S3 are
  **not** bundled; the chart wires to services the operator provides, with
  documented examples.
- **No environment variables carry configuration or secrets** in the pods of the
  chart, the only exception is the migrate hook job below. Everything is in the
  ConfigMap file; the binary gets `--config-file /etc/kleister/server.yaml`.
- Secrets live in Kubernetes Secrets (made by the chart from `secrets.<name>.*`
  or kept by the user with `secrets.<name>.existingSecret`), are mounted
  read-only below `/etc/secrets/<name>/` and the config file refers to them with
  `file:///etc/secrets/<name>/<key>` for every secret setting. The process
  resolves `file://` and `base64://` for all settings marked secret in one place
  (`pkg/config/secrets.go`), so a new secret setting needs only a tag. Secret
  values are never part of the config file or of the values of `config.*`.
- Configuration is delivered as a ConfigMap rendered from `config.*` (the keys
  of `config/config.yml`, nothing chart only) and mounted as a **directory** at
  `/etc/kleister` (no `subPath`), so a changed ConfigMap reaches the pod without
  a restart and the process reloads it (§7.1). The pod annotation
  `checksum/restart` covers the restart keys only: the helper
  `kleister-api.project.hot` lists the hot keys and equals `HotKeys` in code (a
  test keeps both in step).
- Migration: for every networked database a `pre-install,pre-upgrade` hook job
  runs `database migrate`. A hook runs before the ConfigMap, the Secrets and the
  ServiceAccount of the release exist on a first install, so the job mounts
  nothing of the release. It is the one pod with environment variables: the
  database and authorization settings come from values, the passwords from the
  Secret the user keeps or from a Secret that is a hook resource itself
  (`<release>-migrate`, weight below the job, created right before it and kept
  until the next run; the passwords of the release are in it twice, the
  trade-off for a first install without existing Secrets). With the hook the
  chart renders `database.migrate: false` into the server configuration (a
  computed key), so the server waits for the job instead of migrating; without
  it (SQLite on one volume, `migrate.enabled=false` with one replica, or an
  embedded authorization datastore on SQLite, which lives in the pod and which
  the job cannot prepare) the built-in migrations stay on. More than one replica
  without the hook job is refused at render time. The job also prepares a
  networked embedded authorization datastore. `mise run chart:valid` checks that
  no hook references a regular object of the release.
- The chart computes `server.addr`, `server.replicas`, `metrics.addr`,
  `log.pretty`, `log.color` and `auth.config`; they are not set in `config`.
  `authFile` (keys `providers` and `connectors`) becomes `auth.yaml`, its
  entries are appended to the inline ones and names must be unique across both.
  Credentials of providers use the same `file://` references through
  `secrets.providers.existingSecret`.
- A change of only hot keys updates the ConfigMap and leaves the pods alone
  (`checksum/restart` is the checksum of the rendered file without the hot keys
  plus the providers); everything else rolls them. The process watches the
  mounted file, validates it and applies hot keys; a file that is invalid or
  changes a restart key is dropped, logged with the key names and counted in
  `kleister_api_config_reloads_total`. A rotated Secret rolls the pods when its
  value comes from `values.secrets` or its Secret is a different one; generated
  values never change once the Secret exists and a rotated existing Secret is
  not seen by the chart.
- The templates follow one layout in all charts of the platform: `_helpers.tpl`
  (names, labels, profile checks), `_config.tpl` (config file, secrets
  catalogue, checksums, mounts) and `_project.tpl` (what differs per project).
  The chart refuses combinations the server would refuse: `helm template` fails
  with one message per problem.
- `chart/README.md` is generated by helm-docs from `chart/README.md.gotmpl` and
  the `# --` comments of `values.yaml` (`mise run chart:docs`); never edit it by
  hand.
- No cleanup CronJob: cleanup is a scheduled job of the queue (§4.4); until the
  queue exists the server runs it in process, on a fixed interval, it has no
  settings.
- Pods run non-root with a read-only root filesystem.
- Chart has a generated `values.schema.json` (unknown keys, wrong types and
  invalid enum values are refused by Helm), is linted and installed against a
  kind cluster in CI for both the `standalone` and `ha` profiles.

---

## 6. Local development

Developers use **mise** to provision tools and to run the supporting services as
**mise daemons**; no Nix or Docker is required for the default loop. The default
scenario needs **no** daemon: everything is embedded.

- `mise.toml` pins toolchains (Go, Node, task, linters, codegen tools, helm).
- `mise daemons start` brings up exactly the services a scenario needs, so every
  deployment profile can be exercised locally:

  | Daemon              | Purpose                                                         | Port        |
  | ------------------- | --------------------------------------------------------------- | ----------- |
  | `postgres`          | shared database, scaled mode tests                              | 5432        |
  | `mariadb`           | MariaDB compatibility (database, embedded OpenFGA, Dex storage) | 3306        |
  | `rustfs` + `bucket` | S3 compatible store; `bucket` creates the bucket after start    | 9100 / 9101 |
  | `nats`              | external queue, JetStream enabled                               | 14220       |
  | `redis`             | shared rate limiting                                            | 6379        |
  | `openfga`           | external authorization mode                                     | 8081 / 8082 |
  | `keycloak`          | external OIDC provider, realm imported from `hack/keycloak`     | 8180        |
  | `mailpit`           | mail capture, once notifications exist                          | 8025 / 1025 |

- Data directories under `storage/<daemon>` (ignored by git); ports and
  credentials are the defaults in `mise.toml`, per-workstation overrides in
  `mise.local.toml` (untracked, holds the secrets).
- `hack/daemons.env` exports the matching `KLEISTER_API_*` variables and is
  skipped in CI (`hack/unset.env`), where the same services come from CI service
  containers.
- Checks and generators are mise file tasks in `mise-tasks/` (the Taskfile only
  wraps them, `task check` stays the single entry): `schema` (`schema:config`,
  `schema:values`), `schema:check` (stale schemas, example configs against the
  schemas), `chart:docs` (the chart README), `chart:lint` and `chart:valid`
  (every profile in `chart/ci/*-values.yaml`, i.e. `standalone`, `ha` with
  Secrets the user keeps and `ha-created` where the chart makes them,
  kubeconform, hook references and values that must be refused) and
  `bucket:create` (the bucket daemon).
- `task watch:server` and `task watch:frontend` run with live reload;
  `hack/compose/` remains for people without mise.

---

## 7. Configuration

Precedence: flag → environment `KLEISTER_API_<SECTION>_<KEY>` →
`config/config.yml` (or `.json`) → default. Secrets accept `file://` and
`base64://`, are never logged and never returned by the API, and secrets at rest
(provider credentials, webhook secrets) are encrypted with `encrypt.passphrase`.
A JSON Schema of the config file (`config/config.schema.json`) is generated from
the config types (`hack/jsonschema`) and one of the chart values
(`chart/values.schema.json`) from `values.yaml`, both with `mise run schema`
(`task generate`; `mise run schema:check` fails when they are stale). Tests fail
when a flag is missing in the example config, when a key of `values.config` is
not a key of the configuration, or when a secret mounted by the chart is not
marked as secret in the config types. Unknown keys are warnings, invalid
combinations are errors (§5).

### 7.1 Reload

**Partial.** `pkg/config` holds the configuration as an atomic snapshot
(`Watcher.Current`) and reloads it when the config file changes (viper
`WatchConfig` follows the symlink swap of a mounted ConfigMap; debounce 1 s) or
when the safety poll (1 min) finds other content in the config file or in a
`file://` secret. A file that cannot be read, is invalid, or changes a key that
needs a restart is logged with the key names (never the values), counted in
`kleister_api_config_reloads_total{result}` (`applied`, `rejected`, `unchanged`)
and dropped: the running configuration stays. Applied changes are passed to
subscribers; the server applies `log.*` live.

Every key is `hot` or `restart` (`HotKeys`, `RestartKeys` in
`pkg/config/keys.go`, a test fails for a key that is in neither). A key is hot
only when its consumer reads it at use time:

| Class                 | Keys                                                                                                                                          |
| --------------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| hot, applied          | `log.level`, `log.pretty`, `log.color`                                                                                                        |
| hot, consumer planned | `ratelimit.fail`, `ratelimit.<class>.rate`, `ratelimit.<class>.burst`, `i18n.default` (read through `Watcher.Current`)                        |
| restart               | everything else, including all secrets: they are read once at start. A rotated `file://` secret of a restart key is rejected and logged once. |

### Shared platform baseline

This service follows the same platform baseline as the other services of its
family: one configuration vocabulary, one set of embedded/external switches and
one set of base decisions. A key with the same name has the same meaning, the
same values and, unless a row says otherwise, the same default. Project specific
sections follow the baseline table.

**Sources and names.** Precedence from low to high: defaults, config file
(`config/config.yml` or `.json`), environment, flags (viper and cobra). The
environment variable of a key is `KLEISTER_API_<SECTION>_<KEY>`, nested keys
joined with `_`. Secret values accept `file://` and `base64://`, are never
logged and never returned by the API. The configuration is validated at start;
an invalid combination names the offending key and stops the process.

| Section     | Keys (default)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `server`    | `addr`, `host` (public URL, also the base of the Dex issuer), `root`, `cert`, `key`, `templates`, `frontend` (override of the embedded UI), `docs`, `trusted_proxies`, `replicas` (`1`, a hint set by the chart), `strict` (`true`: refuse unsafe combinations; `false`: log loudly)                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| `metrics`   | `addr`, `token`, `pprof`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| `tracing`   | `endpoint`, `sample_ratio`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `log`       | `level` (`info`), `pretty`, `color`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| `database`  | `driver` (`sqlite3`; `postgres`, `mysql`, `mariadb`), `address`, `port`, `username`, `password`, `name`, `options`, `migrate`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `auth`      | `mode` (`embedded`: Dex in process; `external`: the providers), `providers` (list of external OpenID Connect providers, all active at once, each with a `driver`: `oidc` or `entraid`, `name`, `client_id`, `client_secret`, `endpoints`, `mappings`, `admins`), `config` (optional file with the root keys `providers` and `connectors`, a path, `file:///path` or `base64://content`), `provision` (`allow`; `require-preprovisioned`), `link_by` (ordered list of `sub`, `email`, `username`, `upn`; default `sub,email`, with `auth.mode=embedded` `email`), `dex.*` (`connectors` (Dex entries `type`, `id`, `name`, `config`), `storage.*`, `static_users`, `local_users` (`true`), `development`, `client.secret`) |
| `authz`     | `mode` (`embedded`; `external`); embedded datastore `driver`, `address`, `port`, `username`, `password`, `name`, `options` (empty: the main database, SQLite gets its own file); external `api`, `store`, `token`, `tls.*`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `queue`     | `driver` (`embedded`; `nats`), `dlq_max_age` (`720h`, how long dead letters are kept), `address`, `username`, `password`, `token`, `tls.*`; embedded only: `embedded.path` (`storage/queue`), `embedded.store` (`file`; `file`, `memory`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `upload`    | `driver` (`file`; `s3`), `path` (`storage/uploads`), `perms`, `endpoint`, `bucket`, `region`, `access`, `secret`, `pathstyle`, `proxy`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| `ratelimit` | `enabled` (`false`), `driver` (`memory`; `redis`), `address`, `username`, `password`, `fail` (`open`; `closed`), per class `<class>.rate` and `<class>.burst`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| `scim`      | `enabled` (`false`), `token`                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| `encrypt`   | `passphrase` (secrets at rest)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `admin`     | `subjects`, `emails`, `groups` (who is platform admin); bootstrap admin: `create` (`true`), `username` (`admin`), `email`, `password` (secret; empty: random, shown once on stdout), `password_policy` (`initial`; `initial`, `enforce`); `demo`                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `i18n`      | `default` (`en`), `locales` (`en`, `de`)                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |

**Auth providers.** Providers and Dex connectors are configured inline in the
main file (`auth.providers`, `auth.dex.connectors`) or in an optional external
file whose location is `auth.config` (a plain path, `file:///path` or
`base64://content`; YAML or JSON with the root keys `providers:` and/or
`connectors:`, example in `config/auth.yml` and `config/auth.json`). The entries
of the file are appended to the inline ones after loading; names (providers) and
ids (connectors) must be unique across both, a duplicate is a validation error.
`client_id`, `client_secret` and every string in the `config` of a connector
accept `file://` and `base64://` and are resolved after the merge; an
unresolvable reference is an error that names the key, never the value. With
`auth.mode=embedded` upstream logins are Dex connectors (zero are allowed, local
users still work); with `external` at least one provider must exist after the
merge. All three keys need a restart.

**Project sections:** none beyond the baseline yet; mod source and build
settings are added here when they exist.

**Rate limit classes** (shared names): `auth`, `read`, `write`, `upload`,
`scim`. Health, metrics and machine-to-machine transports are never limited.

**Embedded and external.** Embedded components are the default, external
settings take precedence, and every embedded component sits behind an interface
with the same contract test as its external alternative.

| Concern        | Embedded default                                               | External alternatives                                                           |
| -------------- | -------------------------------------------------------------- | ------------------------------------------------------------------------------- |
| Authentication | Dex as a Go library under `/dex`                               | any OIDC issuer (Keycloak, authentik, Kanidm, an external Dex), native Entra ID |
| Authorization  | OpenFGA as a Go library, datastore on the main database        | external OpenFGA                                                                |
| Queue          | NATS inside the process, state on the filesystem if persistent | external NATS                                                                   |
| Database       | SQLite                                                         | PostgreSQL, MySQL, MariaDB                                                      |
| Files          | local filesystem                                               | S3 API (AWS S3, RustFS, MinIO-compatible)                                       |
| Rate limiter   | memory                                                         | Redis                                                                           |

**Topologies.** Two Helm profiles: `standalone` (one replica, everything
embedded, one volume for `storage/`) and `ha` (several replicas, external
database, queue and object storage, authentication and authorization either
external or embedded on the shared database). With `replicas > 1` the server
refuses to start (`server.strict`) on SQLite (application, OpenFGA or Dex
storage) and on the embedded queue.

**Access tokens.** `klt_<kind>_<random><checksum>`, kinds `pat` and `sat`; only
a SHA-256 hash and a display hint are stored, shown once, scoped (`read`,
`write`), expiring (at most `auth.token.max_lifetime`), revocable. Effective
rights are the intersection of the token scope and the permissions of the owner.
A token cannot create tokens.

**Users and Dex.** Two kinds of user exist, and the line between them is who
holds the credential.

- **Local users** (`auth.dex.local_users`, default `true` with
  `auth.mode=embedded`) use Dex's built-in password connector
  (`enablePasswordDB`). Dex stores the bcrypt hash, renders the login form,
  verifies the password and issues the tokens, so it owns the **credential and
  the authentication**. Kleister never stores a password; it compares one only
  in the self-service change below and leaves all other verification to Dex. It
  manages these entries through Dex's own API implementation **in process** over
  Dex's storage (no gRPC listener): create, update the hash, delete, list. The
  Dex `userID` is the Kleister user id, which keeps the password entry and the
  user record one to one. A password is bcrypt-hashed in the request that
  carries it and is never persisted or logged by Kleister.
- **Connector users** (LDAP, GitHub, OIDC, SAML, …) keep their identity
  upstream. They exist in Kleister only as claims at login or as a SCIM record
  before the first login.

Kleister owns the user **record**: profile, locale, `active`, groups, OpenFGA
tuples and access tokens. The record is created by the first login
(`auth.provision: allow`), by SCIM, or together with a local user, and is
matched by `auth.link_by`. Dex's `sub` is opaque (it encodes connector and
upstream id), so a SCIM `externalId` cannot match it: with embedded Dex the rule
is a verified `email` or the `username`, while a local user links exactly
because Kleister chose the `userID`. With an external issuer `sub` is preferred.

Lifecycle of a local user: an admin creates it with the API, the UI or
`kleister-api user create`; deactivation sets `active=false`, which Kleister
enforces immediately, removes the Dex password entry and revokes the user's
refresh tokens and offline sessions. Dex has no sign-up, no password reset by
e-mail and no disabled flag, so admins reset passwords. **Self-service password
change:** a signed-in local user supplies the old and the new password in the
UI; Kleister compares the old one with the hash of the Dex entry in process,
writes the new bcrypt hash and revokes the user's other sessions. The password
exists in Kleister only for that request and is never stored or logged.
`auth.dex.static_users` remains as a read-only, config-seeded list for
development. Production installs with an upstream directory use a connector
instead. `[VERIFY]` the in-process API of the pinned Dex version and the exact
`sub` encoding of the `local` connector.

**Bootstrap admin.** With `auth.mode=embedded` and `auth.dex.local_users`,
`admin.create` (default `true`) makes sure one local platform admin exists at
every start, from `admin.username`, `admin.email` and `admin.password` (a
secret; `file://` and `base64://` work). Its **identity** (username, e-mail,
`active`, the `platform#admin` tuple) is reconciled on every start, so the flags
stay the source of truth for who the bootstrap admin is. Its **password**
follows `admin.password_policy`:

| `admin.password_policy` | Behaviour                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `initial` (default)     | The password is set only when the Dex entry is created. Later starts never touch the hash, so the admin can change it in the UI. A new admin always gets a password: `admin.password`, or when that is empty a generated one (`pkg/secret`, 24 alphanumeric characters) that is written once to stdout of the process as a marked block, never to the log (`kleister-api token create` writes it to stderr, stdout stays the token). There is **no built-in default password**. |
| `enforce`               | A set `admin.password` is applied on every start (declarative, for GitOps); a change made in the UI is reverted at the next start. An empty `admin.password` changes nothing of an existing admin (nothing to enforce, never regenerated).                                                                                                                                                                                                                                      |

Dex keys password entries by e-mail, so a changed `admin.email` renames the
entry and carries the existing hash over. With `auth.mode=external` or
`auth.dex.local_users=false` the keys `admin.create`, `admin.username`,
`admin.email`, `admin.password` and `admin.password_policy` are ignored with a
log line, and only `admin.subjects`, `admin.emails` and `admin.groups` apply.

**User command.** `kleister-api user` manages local users directly against the
database and Dex storage with the same configuration as the server. It needs
neither a running server nor an API token, so it also serves as the recovery
path after a lockout:

| Command                                              | Effect                                                                                                                                       |
| ---------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------- |
| `user list`                                          | List users (`--output table                                                                                                                  | json`, `--active`, `--admin`) |
| `user show <id\|username\|email>`                    | Show one user                                                                                                                                |
| `user create`                                        | `--username`, `--email`, `--name`, `--locale`, `--admin`, and the password through `--password-file`, stdin or an interactive prompt         |
| `user update <ref>`                                  | Change profile fields, e-mail or locale                                                                                                      |
| `user delete <ref>`                                  | Delete the record, the Dex entry, the tuples and the tokens                                                                                  |
| `user activate <ref>` / `user deactivate <ref>`      | Toggle `active`; deactivation also revokes sessions                                                                                          |
| `user password <ref>`                                | Set a new password (prompt, `--password-file` or stdin; a password on the command line is refused unless `--insecure-cli-password` is given) |
| `user admin grant <ref>` / `user admin revoke <ref>` | Add or remove the platform-admin tuple                                                                                                       |

The command goes through the same service layer as the API (record, Dex entry
and tuples in one step), so the two cannot drift. It only manages local users;
connector users are managed upstream or by SCIM, and for them only `list`,
`show` and `deactivate` are allowed. Changes are visible to a running server
because the state is in the database, and cached entries are invalidated through
the queue broker where available. `[VERIFY]` SQLite locking when the server is
running (WAL and busy timeout).

**Locales.** The server keeps gettext catalogs in `locales/` (`messages.pot`,
`<lang>.po`), the web interface nested JSON files in `frontend/i18n/locales/`
(`en.json`, `de.json`); English is the source and the fallback. Checks verify
that the template matches the code, key parity and placeholders.

**Local development.** mise daemons (pitchfork) with the shared names:
`postgres`, `mariadb`, `rustfs` plus `bucket`, `nats`, `redis`, `openfga`,
`dex`, `keycloak`, `mailpit`. The default loop needs none of them.

**Base decisions** (shared; change them in every service or in none):

| #   | Decision                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| --- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| P1  | No own authentication: no passwords, login forms, MFA or credential sessions. Dex is embedded by default and replaceable by any OIDC provider.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| P2  | `pkg/authn` is kept as a thin OIDC relying party with a native `entraid` driver; Google, GitHub, Gitea and GitLab come from Dex connectors.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P3  | Dex and OpenFGA are embedded as Go libraries in the same process, never as child processes.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P4  | Dex owns credentials and authentication: local users live in its built-in password connector (`enablePasswordDB`), connector users upstream. The application owns the user record (profile, state, groups, tuples, tokens), manages Dex's password entries through Dex's API in process, and never stores a credential.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| P5  | SCIM pre-provisions users and groups, linked at first sign-in by `auth.link_by`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| P6  | OpenFGA is derived state with a rebuild command; handlers write tuples through one service.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P7  | OpenFGA on MariaDB works through patches of upstream's MySQL migrations, applied in memory at start (`pkg/authz/migrations.go`), only for the embedded server and without a fork, dropped when upstream fixes it; fallback is an embedded datastore on SQLite or PostgreSQL.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| P8  | Work is carried by a **durable queue**, not by polling database rows. The queue is NATS JetStream (work-queue streams with ack, redelivery and dead letters) behind one `queue` interface: `embedded` (JetStream in process, no listener, file store at `queue.embedded.path`, default `storage/queue`, on the same volume as SQLite and local uploads), or `nats` (external cluster, replicated streams). A change that must commit atomically with a domain change (tuple writes, deprovisioning) writes a small **outbox** row in the same transaction; a relay publishes it and deletes it. Wake-ups, cancellation, invalidation and live fan-out use the plain broker with at-most-once semantics. Handlers are idempotent, schedules fire once through a unique key, and a periodic reconcile re-derives state so a lost job heals. `queue.embedded.store` is `file` by default; `memory` is for tests and ephemeral setups. The embedded queue is refused with more than one replica. |
| P9  | Files go through `upload` with `file` and `s3`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| P10 | Rate limiting is optional and off by default.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| P11 | English and German in backend and frontend: gettext catalogs in `locales/` for the server, JSON files for the web interface.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| P12 | CLI and language SDKs live in their own repositories and are generated from the published OpenAPI document.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| P13 | Local services run as mise daemons.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| P14 | The bootstrap admin is a **local Dex user** created from `admin.*` at start. Identity (username, e-mail, platform-admin tuple) is reconciled on every start; the password follows `admin.password_policy`: `initial` (default, set only when the entry is created, never overwritten) or `enforce` (applied on every start). There is no built-in default password. Local users are managed offline with the `user` subcommand of the server binary.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |

---

## 8. Security

- No credentials stored by Kleister; identity comes from OIDC only.
- Deny by default: a request without an explicit OpenFGA allow is rejected.
- Tokens: hashed at rest, scoped, expiring, revocable, shown once.
- Strict input validation (`pkg/validate`), upload scanning hooks, SSRF
  protection on all outbound fetches (upstream sync, webhooks).
- Secure headers, CSRF protection for cookie flows, CORS allowlist.
- Dependencies are scanned in CI; releases are signed (cosign) and ship an SBOM.
- Vulnerabilities are reported privately as described in `CONTRIBUTING.md`.

---

## 9. Quality and delivery

- Tests: Go unit tests with in-memory SQLite for stores, mocks via mockgen;
  integration tests per deployment profile (external OpenFGA, NATS, S3) using
  mise daemons (developers) or throwaway test containers
  (`mise run test:container`, agents); Vitest for the frontend.
- CI gates: gofmt, vet, revive, golangci-lint, eslint, tests, OpenAPI
  validation, generated-code drift check, i18n key parity, Helm lint.
- Commits carry a DCO sign-off; PRs are squashed.
- Releases: goreleaser binaries, container images, Helm chart, changelog.
- Backward compatibility: config keys and `/api/v1` are stable within a major
  version; deprecations are announced one minor release ahead.

---

## 10. Open questions

1. Scope of the Entra ID native integration (group overage handling, app roles
   vs. groups).
2. Whether worker-only replicas need a reduced HTTP surface (health and metrics
   only).
3. Removal timeline for the deprecated OAuth2 drivers in `pkg/authn`.
4. Whether Dex's SQL storage can safely share the application database on every
   engine (table name clashes, MariaDB specifics) or needs its own
   database/schema by default. Verify with a spike before embedding Dex.
5. Whether SCIM needs several tokens (one per IdP) in the first release.
6. Whether the library APIs of the pinned Dex and OpenFGA versions are stable
   enough to embed; a component that cannot be embedded is a `decision` issue,
   not a silent fallback to a subprocess.

---

## 11. Decisions

| Date       | Decision                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| ---------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 2026-12-24 | Kleister does not implement authentication. Dex is embedded by default and replaceable by any OIDC provider.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 2026-12-24 | `pkg/authn` stays as a thin OIDC relying party with an Entra ID driver; per-provider OAuth2 parsers are removed in favour of Dex connectors.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 2026-12-25 | Configuration vocabulary and base decisions P1 to P13 (§7) are shared with the sibling services.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| 2026-12-25 | In embedded mode Dex's built-in password connector (`enablePasswordDB`, `auth.dex.local_users`) holds the credentials and does the authentication for local users; Kleister keeps the user record and manages Dex's password entries in process. Pre-provisioned users link by verified e-mail or username because Dex's `sub` is opaque.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 2026-12-28 | Routing and authorization derive from `openapi/v1.yaml`: the handlers are registered from the generated server interface and the `x-authz` of each operation is enforced by one middleware that also loads the records of the path. The hand-written route tree and the per-route allow and load middlewares are gone. `kleister-api routes` lists the routes. A denied relation answers `404` (platform rules `403`), a check that cannot be decided `503`; `session: true` marks the operations an access token may not call.                                                                                                                                                                                                                                                                                                                                      |
| 2026-12-28 | A job of the durable queue that exhausts its deliveries or fails permanently moves to the stream `JOBS_DLQ` instead of being dropped; platform admins list, retry and discard dead letters through the API and the UI; `queue.dlq_max_age` (restart) bounds how long they are kept.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 2026-12-28 | The contract has two security schemes only, `Header` and `Bearer`, each carrying an OIDC token or a `klt_` access token; the basic scheme is removed because a password cannot work with Dex or external identity providers.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| 2026-12-28 | `routes` is a top level command and `server` only runs the server; `token create                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     | list | revoke`creates access tokens headless in the database for scripting. All service account operations are`session: true`. |
| 2026-12-28 | Personal and service account access tokens (`klt_pat_`, `klt_sat_`) are accepted as bearer credentials next to the sessions of Dex or external issuers, are bound to a live owner, limited by `auth.token.max_lifetime`, and cannot manage tokens. `GET /profile/token` is removed.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                  |
| 2026-12-28 | The legacy session JWT login is gone: `/auth/login`, `/auth/refresh`, `/auth/redirect`, `/auth/providers`, `/auth/{provider}/*`, `/auth/verify`, the per-provider OAuth2 drivers, `ByCreds` and the keys `auth.session.secret`, `auth.session.expire`, `auth.dex.client.secret` and the provider keys `callback` and `verifier`. `pkg/authn` is a generic OIDC resource server: Header and Bearer carry a `klt_` access token or an OIDC token of the issuer, users are linked by `auth.link_by` or provisioned, admins come from the existing admin claim mapping. `auth.mode=embedded` runs Dex in the server process (`pkg/authn/dex`) with `auth.providers` as connectors, `auth.mode=external` trusts the `oidc` and `entraid` providers. The bootstrap admin is seeded into Dex from `admin.*`. The only route under `/auth` is the public `GET /auth/config`. |
| 2026-12-28 | The SPA is the public client `web` with authorization code and PKCE, scopes `openid profile email groups offline_access`, against the issuer listed by `GET /auth/config`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| 2026-12-28 | The session lifetime is configured in the embedded Dex, not by Kleister: `auth.dex.expiry.id_tokens` (`24h`), `auth.dex.expiry.refresh_idle` (`168h`, Dex `validIfNotUsedFor`) and `auth.dex.expiry.refresh_absolute` (`720h`, Dex `absoluteLifetime`), restart class, positive with idle not above absolute, ignored with `auth.mode=external`. The SPA renews its tokens by the `expires_in` of the issuer.                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 2026-12-24 | Access tokens are opaque, hashed, scoped and can only narrow the owner's rights; SCIM uses a static secret.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 2026-12-24 | OpenFGA is embedded as a library (same engine as the app, SQLite file for SQLite) and swappable for an external instance; MariaDB works through a patch set applied at build time that is dropped once upstream fixes it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| 2026-12-25 | Durable queue on NATS JetStream, embedded in process with a file store under `storage/queue`; a small outbox table covers changes that must commit atomically.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| 2026-12-28 | Periodic background work (the cleanup of expired tokens) runs as jobs of `pkg/jobs` on the durable JetStream queue with one enqueue id per period, so several replicas work it once; the commands have no tickers. Tracing (`pkg/tracing`, `tracing.endpoint`, `tracing.sample_ratio`) is part of the baseline. Redis is no queue driver, it stays for rate limiting only. `/readyz` reports each dependency and always answers 200, `<namespace>_dependency_up` exposes them as metrics.                                                                                                                                                                                                                                                                                                                                                                            |
| 2026-12-28 | The embedded Dex always stores in the main database through `pkg/authn/dex/store`, our own implementation of Dex's `storage.Storage` on bun (SQLite, PostgreSQL, MariaDB) on the table `dex_objects`, so no Dex SQL storage, no `mattn/go-sqlite3` and no CGO are involved. The keys `auth.dex.storage.*` are gone. Dex's conformance suite must pass against it on all three databases; a Dex update that changes the `Storage` interface fails the build on purpose.                                                                                                                                                                                                                                                                                                                                                                                               |
| 2026-12-28 | The look of the embedded Dex (name, logo, favicon, theme) is fixed by the project and not configurable: the keys `auth.dex.theme.*` are gone. The pages show the product name, the logo and favicon are embedded assets served from the Dex mount under `theme/`.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    |
| 2026-12-28 | The bootstrap admin respects `admin.password_policy`: a new admin always gets a password, `admin.password` or a generated one (`pkg/secret.Generate(24)`) that is printed once to stdout (stderr for `token create`) and never logged, which deliberately relaxes 'never print a password' for exactly this case; an existing admin changes only with `enforce` and a set `admin.password`. Without `admin.password` read the first start's output (`kubectl logs` in the chart).                                                                                                                                                                                                                                                                                                                                                                                    |
| 2026-12-28 | Authorization has one strict order (authenticate, session, platform refusal, load records, relations by id) and one strict rule validation at start; user routes address people only; migrations create every table in their final shape (no ALTER for columns introduced on an unreleased branch); dead letters redact credentials in the error text.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 2026-12-28 | The migrations at server start are optional: `database.migrate` (default true, restart class). A single node keeps the built-in ones, a chart deployment migrates in the hook job and renders `false`, and with `server.replicas > 1` `true` is refused. With `false` the server waits for the job and never writes the schema.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| 2026-12-25 | Bootstrap admin is a local Dex user from `admin.*` with `admin.password_policy` (`initial`, `enforce`); local users are managed with the `kleister-api user` subcommand.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 2026-12-24 | CLI and SDKs live in their own repositories, generated from the published OpenAPI document.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| 2026-12-24 | Rate limiting is optional and off by default.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| 2026-12-24 | Languages: English and German, with catalogs for frontend and backend.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| 2026-12-25 | Configuration vocabulary, driver names and defaults follow one shape across the product family (§7).                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| 2026-12-25 | The chart delivers the whole configuration as a generated ConfigMap mounted as a directory and all secrets as mounted files referenced with `file://`; no environment variables in the pods except the migrate hook job, which carries its own minimal settings. Keys are `hot` or `restart`, the process reloads with viper (§7.1). Config and values schemas are generated (`mise run schema`), checks are mise tasks.                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| 2026-12-29 | The OpenFGA patches for MariaDB exist: `DROP INDEX` with a `LOCK` clause becomes `ALTER TABLE … DROP INDEX`, replaced in memory in upstream's embedded MySQL migrations, which the embedded engine then runs itself. The authorization tests run on PostgreSQL and MariaDB.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |

[weblate]: https://hosted.weblate.org/
