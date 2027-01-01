# ADR 0076 — Client token pairing mirrors the occulited protocol

- **Status**: accepted (2026-09-29)
- **Related**: [ADR 0075 — Token credentials](./0075-token-credentials.md),
  `internal/pairing`, `internal/pairingcode`; the asking side towards an
  openccu-lite box is the `occulited` package of the go-hmrpc module

## Context

Since 0.79.0 this daemon *asks* an openccu-lite box for its API token by
code pairing: no secret is copied by hand, both sides derive a six-digit
code, and the box's administrator approves by typing it. External
clients of this daemon — openccu-loom-client above all, and through it
the Home Assistant integration — still start from a manually created
bearer token: create it in the tokens panel, copy it, paste it into the
client.

## Decision

The daemon grows the *answering* side of the same protocol, so both
pairings feel identical:

1. **Wire contract** (`/api/v1/pairing`, unauthenticated, ADR-numbered
   here): the client sends `commit = SHA-256(client_nonce)` and gets
   `{id, poll, nonce, expires_in, interval, fingerprint}` back. Both
   sides derive `code = six digits of SHA-256(nonce ‖ client_nonce ‖
   fingerprint)`; the client reveals its nonce with the first poll
   (commit-reveal, so an interceptor cannot search for a certificate
   whose code collides). Polls authenticate with
   `Authorization: Pairing <poll>`; the approved answer carries the
   token exactly once. The derivation function is shared with the
   asking side (`pairingcode.Code` in `internal/pairingcode`).
2. **The typed code is the approval.** The admin card lists revealed
   requests; the administrator types the six digits read off the asking
   client. A wrong code rejects the request and mutes its
   (address, app) pair — a mismatch means the code compared belongs to
   a different request than the one asking.
3. **Roles instead of scope areas.** loom's token model is role-based,
   so the ask names `viewer` or `operator`. `admin` is never pairable —
   the same line occulited draws around `auth:admin`: a credential with
   administrative reach is created deliberately in the tokens panel,
   not approved from a network request.
4. **Limits are part of the protocol**: five-minute lifetime, five
   pending at most and three of them per address, ten per hour per
   address, one pending per (address, app) — a second ask is refused,
   not a replacement — ten-minute mute after a rejection. The pending
   and hourly counts take an IPv6 /64 as one address; the mute and the
   one request per app go by the full address. A request whose nonce is
   not revealed within 30 seconds expires, because nobody sees it until
   then. Local networks only (by
   RemoteAddr, deliberately not X-Forwarded-For — the same policy as
   the login rate limiter; behind a reverse proxy, the proxy gates
   pairing exactly as it gates login).
   The asking side is a program, never a web page: an ask with an
   `Origin` header is refused whatever the CORS list says, which also
   covers a page whose name was rebound to the daemon's address, and the
   body has to be declared as `application/json`, which a form cannot do.
5. **Switchable**: `north.rest.auth.pairing.enabled` (default on,
   restart-required). Off removes the unauthenticated routes' function
   entirely; nothing else about tokens changes.

## Consequences

- A paired token is an ordinary token: same store, same audit trail
  (`token_create` with a `paired` note plus a `pairing_approve` /
  `pairing_reject` entry), same revocation. Its subject starts with
  `paired:`, which no new local account may take.
- A decided request stays readable until its announced expiry, and for at
  least a minute. A token its client never fetched is revoked then, or as
  soon as the client withdraws, with a `token_revoke` entry.
- A program that announces `confirm` in its ask (2027-01-01) can fetch the
  token again until it confirms it with `POST /pairing/{id}/confirm`. A token
  it does not confirm is revoked when the request ends, at least a minute
  after it was first fetched. The daemon lists `pairing.confirm.v1`; an
  older daemon refuses the announcement as an unknown field.
- To a program that announces nothing the answer that carries the token is
  sent once. When the connection dies under it, the token stays valid
  although nobody has it: remove it in the tokens panel and ask again. Nothing
  is revoked here, because the daemon cannot tell a lost answer from a program
  that has its token and does not know the confirmation.
- A program that lost its poll secret waits until its first request is
  decided or expired before it can ask again.
- Requests live in memory only. A restart voids unapproved requests,
  which is what an operator expects of an unapproved credential ask. A
  token that was approved but not fetched or confirmed before the restart stays in the
  store and is removed by hand in the tokens panel.
- The pending list reaches operators through the admin card (live via
  the `pairing.requests_changed` broadcast) and as a `pairing:pending`
  operator warning.
- openccu-loom-client implements the asking side against this contract;
  the Home Assistant config flow can then offer "pair with the daemon"
  instead of a token paste.

## Alternatives considered

- **Reusing occulited's scope areas** would have invented a scope model
  loom does not have; roles are what its tokens carry.
- **Approval by click without typing the code** drops the
  man-in-the-middle binding — the typed code is what proves the
  administrator saw the *asking client's* screen, not just a row in a
  list.
- **Persisting pending requests** buys nothing: a request outliving a
  daemon restart is a credential ask nobody is looking at.
