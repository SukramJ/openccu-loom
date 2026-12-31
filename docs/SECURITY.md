# Security

How OpenCCU-Loom protects the surfaces it exposes — the daemon's threat
model, authentication options, secret handling, and the limitations you
need a reverse proxy to cover.

!!! info "Who this page is for"
    Operators who run the daemon on a network and need to understand its
    security posture before exposing it beyond `localhost`.

## Threat model

The daemon bridges in-use Homematic devices to MQTT, REST/WebSocket, a
web UI and (optionally) a Matter fabric. The assets worth protecting and
how the code defends them:

| Asset | Threat | Mitigation in the code |
|---|---|---|
| CCU credentials (`centrals[].password`) | Disclosure through a config dump | The `password` field is marked `cfg:"secret"`; secret-classed values are encrypted at rest and never echoed back by the config read endpoints. |
| Config secrets at rest (OIDC client secret, MQTT password, token map, Matter DAC key, …) | Theft of the data directory | AES-256-GCM sealing with an `enc:v1:` prefix; master key from `OPENCCU_LOOM_SECRET_KEY` or an auto-generated `secret.key` (mode `0600`). See [Secrets at rest](#secrets-at-rest). |
| Matter fabric credentials (operational keys, IPKs, group keys, resumption secrets) | Theft of the database or a backup | Sealed in the database under a key derived from the master key; a start without the key keeps the bridge off. See [Matter credentials at rest](#matter-credentials-at-rest). |
| Session cookie | XSS / session theft | `openccu_loom_session` is `HttpOnly` + `SameSite=Lax`; `Secure` is set when the daemon is told it sits behind TLS. 12-hour server-side TTL; revoked on logout. |
| Mutating REST/UI requests | Cross-site request forgery | Double-submit CSRF token (cookie `openccu_loom_csrf` + `X-CSRF-Token` header / `_csrf` form field), enabled by default. See [CSRF](#csrf). |
| API tokens and passwords | Timing side-channel on comparison | `crypto/subtle.ConstantTimeCompare` for both bearer-token and Basic-password matching. |
| Bearer token storage | Token leak from the management API | The raw token is returned **only once at creation**; list/audit views expose just a stable ID: the first 16 hex characters of the token's SHA-256. |
| ID token from the IdP | Forged / tampered token | RS256 signature verified against the IdP's JWKS; `issuer`, `audience`, and `exp` validated; PKCE (`S256`) protects the code exchange. See [OIDC signature verification](#oidc-signature-verification). |
| Transport in the clear | Eavesdropping on the LAN | Plain HTTP by default; set `north.rest.tls_cert_file` and `tls_key_file` to serve HTTPS directly, or terminate TLS at a reverse proxy. See [TLS posture](#tls-posture). |
| Request floods | Resource exhaustion on REST | Optional per-identity rate limiter (off by default) plus request timeouts; production should also rate-limit at the proxy. See [Known limitations](#known-limitations). |

## Authentication flows

The daemon supports four ways to authenticate, configured under
`north.rest.auth`. Each can be enabled independently. Step-by-step setup
lives in the [authentication admin guide](admin/auth.md); this is the
summary.

| Scheme | How a client presents it | Backed by |
|---|---|---|
| Basic | `Authorization: Basic …` (the same accounts back the web UI login) | user table in the database (bcrypt hashes); `north.rest.auth.users` is taken over into it once |
| Bearer / API token | `Authorization: Bearer <token>` | token table in the database (SHA-256 of the token); `north.rest.auth.tokens` is taken over into it once |
| Session | `openccu_loom_session` cookie issued after a successful login | SQLite-backed save-through session store (survives restart), 12-hour TTL |
| OIDC | browser redirect to the IdP, authorization-code + PKCE | `north.rest.auth.oidc.*` |

Roles are coarse: `admin` ⊇ `operator` ⊇ `viewer`. Mutating endpoints
gate on `operator`; dangerous endpoints (delete device, install mode,
backups, config edits, user/token management) gate on `admin`.

## Secrets at rest

Config fields tagged `cfg:"secret"` — CCU passwords, the MQTT password,
the OIDC client secret, the bearer-token map, and the Matter
commissioning passcode / DAC key — are encrypted before they are written
to the SQLite store.

- **Algorithm:** AES-256-GCM. Sealed values carry an `enc:v1:` prefix so
  the scheme can be versioned later.
- **Master key resolution (in order):**
    1. `OPENCCU_LOOM_SECRET_KEY` — a base64-encoded 32-byte key in the
       environment. Takes precedence when set.
    2. `<data_dir>/secret.key` — auto-generated on first boot with file
       mode `0600`.
- **Resilient fallback:** if no key can be resolved or created, the
  daemon logs a warning and stores secret values **in plaintext** rather
  than refusing to start. Encryption is a hardening layer, not a boot
  dependency.
- **CCU passwords are refused, not downgraded.** Without a master key, a
  CCU password saved with a CCU connection (the CCU settings, the
  first-run wizard, a CCU added at runtime, or the YAML seed) would land
  in the database in the clear. The daemon refuses that write instead;
  over the REST API it answers `400` *Password cannot be stored*. Setting
  `security.allow_plaintext_secrets: true` (default `false`) accepts the
  cleartext write. The flag is read on every save, so changing it needs
  no restart, and it changes nothing while a master key is available —
  the password is encrypted either way. See
  [Configuration](admin/configuration.md#security).

!!! warning "A malformed `OPENCCU_LOOM_SECRET_KEY` is fatal"
    A present-but-invalid env key (wrong length or not base64) stops the
    daemon — that is an operator mistake worth surfacing loudly. A
    missing key only downgrades to the plaintext fallback.

### Matter credentials at rest

The Matter bridge's credentials — every fabric's operational private key,
its IPK, group keys, CASE resumption secrets, ICD keys and door-lock
credential data — are **sealed** in the database under a key derived from
the same master key (HKDF-SHA256, a label of its own; ADR 0092). A copy of
`openccu-loom.db`, its free pages and its `-wal` included, does not give
them away without the master key. Certificates, fabric and node IDs and
ACLs stay readable; sealing protects confidentiality, not integrity.

- **Automatic.** The first start that resolves a master key seals an
  existing store and scrubs the clear bytes out of the file. Without a
  master key the store stays clear, as the configuration secrets do.
- **One-way, fail-closed.** Once sealed, every start needs the key. A start
  without it, or with another key, keeps the bridge off — the rest of the
  daemon runs — and the `matter.bridge` health component says why. Nothing
  is erased automatically; see [Troubleshooting](admin/troubleshooting.md#lost-secretkey).
- **Rotation.** `openccu-loom secret rotate` (daemon stopped) moves the
  configuration secrets and the Matter store to a new master key; see
  [Rotating the master key](#rotating-the-master-key).

### Rotating the master key

Stop the daemon, then run:

```sh
openccu-loom secret rotate --config /path/to/config.yaml
```

It generates a new key (or takes `--new-key <base64>`), re-seals every
configuration secret and the Matter store under it, scrubs the file and
installs the key as `secret.key`. With `OPENCCU_LOOM_SECRET_KEY` it prints
the new key instead; set the variable to it before the next start. The
command refuses while the daemon runs (it holds a lock on the data
directory). An interrupted rotation is finished by running the command
again — with an environment key, pass the printed key back with
`--new-key`. Backup archives written before the rotation open only with
the old key: keep it as long as you keep them.

## Login throttling and session lifetime

- **Login throttling is always on.** Password attempts are limited per
  client IP address: a burst of 5, then one attempt per second. Every
  `POST /api/v1/auth/login` counts, as do the first-run wizard's CCU
  probe and pairing calls and the start of a client pairing request
  (`POST /api/v1/pairing`). HTTP Basic credentials are throttled on
  every route from the same budget; there a credential that verifies
  costs nothing. A source over its budget gets `429` with a
  `Retry-After` header — for a Basic credential even when it is
  correct, so a guess cannot be confirmed by the status code. There is
  no setting for it.
  The address is the direct peer of the connection; behind a reverse
  proxy every client therefore shares the proxy's budget. List the proxy
  in `north.rest.auth.trusted_proxies` (addresses or networks, restart
  needed) and the address it appends to `X-Forwarded-For` counts instead.
  List only proxies that append the client's address, and no network that
  also holds clients, such as the whole home network: otherwise a client
  can choose the address it is counted for.
- **Session lifetime.** A login session lasts at most 12 hours.
  `north.rest.auth.session_idle_timeout` additionally ends a session
  that has not been used for that long, even while its 12 hours are
  still running — it caps how long a stolen but unused cookie stays
  usable. The live connection and the live log view opened with the
  session end with it; what arrives over them does not count as use, so
  a page that only displays live values is signed out as well. The
  default `0` disables the idle check. A change takes effect after a
  restart.

## CSRF

Browser-facing mutating requests are guarded by a double-submit token,
controlled by `north.rest.csrf_enabled` (default **true**).

- The daemon sets a JS-readable cookie `openccu_loom_csrf`. The SPA
  echoes it back in the `X-CSRF-Token` header, the only place that counts.
- Safe methods (`GET`, `HEAD`, `OPTIONS`) pass through untouched.
- **Bearer tokens bypass CSRF on purpose:** a browser never attaches an
  `Authorization: Bearer` header on its own, so a foreign page cannot
  produce an authenticated request. `curl` / CI / automation using a
  bearer token are therefore unaffected by the token check. What counts
  is the credential that signed the request in, not a header that is
  merely present.
- **Requests through Home Assistant's ingress need the token**, like those
  of a session: Home Assistant signs them in by a cookie of its own.
- **Basic auth is only conditionally exempt.** Once a browser has cached
  Basic credentials for the daemon's origin it replays the
  `Authorization` header on requests *any* site triggers — that is
  ambient authority, exactly like a session cookie. A Basic-authenticated
  request therefore skips the token check only when it carries no
  evidence of coming from a browser on another site (`Sec-Fetch-Site`, or
  an `Origin` that is neither the request host nor the proxy-forwarded
  host). Scripts stay exempt; a cross-site browser request must present
  the double-submit token, which a foreign origin cannot read.
- The WebSocket handshake applies the same rule to its Origin allow-list:
  a handshake signed in by a Bearer token skips the Origin check,
  a Basic-authenticated one does not.
- `north.rest.csrf_secure` (default **false**) adds the `Secure` flag to
  the CSRF cookie — turn it on when the daemon is behind HTTPS.

## TLS posture

The REST/WebSocket listener, which also serves the web UI, speaks
**plain HTTP by default**. Two ways to HTTPS:

- Set `north.rest.tls_cert_file` and `north.rest.tls_key_file`
  (PEM). The same port then serves API and web UI over HTTPS. The
  certificate content is reloaded on file change and after an upload
  through `POST /api/v1/admin/tls/certificate`; switching HTTPS on or
  off needs a restart. When the configured files are missing or do not
  form a pair, HTTPS stays on with a temporary self-signed certificate:
  the browser warns, the log names the reason, and the right certificate
  can be uploaded in the web interface. In the Home Assistant add-on the
  sidebar keeps working either way: the Supervisor, and only it, is served
  over plain HTTP, on the network inside the host.
- Or put a reverse proxy (Traefik, Caddy, nginx) in front, and set
  `north.rest.csrf_secure: true` so the CSRF cookie carries the
  `Secure` flag.
- South-bound to the CCU, set `centrals[].tls: true` to use HTTPS for
  XML-RPC / JSON-RPC. `centrals[].tls_insecure_skip_verify` disables
  certificate verification — use it only against a self-signed CCU on a
  trusted network.
- North-bound to MQTT, a `tls://` (or `mqtts://`) broker URL enables
  server-side TLS.

## OIDC signature verification

Both OIDC callback paths (the SPA REST callback and the bootstrap-UI
callback) verify the ID token before issuing a session:

- **Signature** — the RS256 signature is checked against the provider's
  JWKS (`internal/auth/oidc/jwks.go`), fetched from the `jwks_uri`
  advertised by the IdP's discovery document and cached with a freshness
  TTL. Only `RS256` is accepted; a token that is unsigned, uses another
  algorithm, or is signed by a key the IdP does not publish is rejected.
- **Claims** — the `issuer` is pinned to the discovered issuer, the
  `audience` must contain the configured `client_id`, and `exp` is
  enforced (with a small clock-skew leeway; `nbf` too when present).
- **Code exchange** — PKCE (`S256`) protects the authorization-code
  exchange.
- **Role** — a valid token alone opens nothing. The claim named by
  `role_claim` has to give a role, by its own name or through
  `role_mapping`; `allow_without_role: true` lets everybody of the provider
  in as `viewer`. The session subject starts with `oidc:`, so it is never
  the one of a local account.
- **Addresses** — the login page and every address of the provider are
  followed on `https` only (`http` on localhost), and its answers have a
  size limit.

!!! note "Transport trust still matters"
    Verification relies on reaching the IdP's JWKS over a trustworthy
    connection. Keep the `issuer` on TLS and treat the OIDC
    `redirect_url` as a same-origin value. A provider that does not
    advertise a `jwks_uri` cannot be verified, so logins against it are
    refused.

## Known limitations

- **No built-in REST rate limiting by default.** A per-identity limiter
  exists (`north.rest.rate_limit.enabled`) but ships off. The expected
  production position is a reverse proxy handling rate limiting and WAF
  duties in front of the daemon.
- **mTLS on MQTT is not exposed in YAML.** The MQTT adapter accepts a
  `*tls.Config` programmatically, but there are no config keys for
  client cert/key files yet. Server-side TLS via a `tls://` broker URL
  works.
- **In-memory Basic user store.** The default YAML-seeded Basic-auth
  user store lives in memory. Login sessions and dynamically created API
  tokens are SQLite-backed and survive a restart: browser sessions
  hydrate from the `auth_sessions` table on boot (save-through cache; see
  ADR 0041), and tokens are persisted as SHA-256 hashes (a token is a random
high-entropy secret, so a fast hash suffices; the raw value is never
stored). A restart
  therefore no longer logs active browsers out.

## Verify before a release

The security-relevant release gate (lint with `gosec`, `go vet`,
`-race`, license/CGo scans, contract and integration tests) lives in the
developer testing guide rather than here, so the operator-facing posture
and the contributor checklist do not drift apart. See the developer
testing documentation under `docs/developer/testing.md`.
