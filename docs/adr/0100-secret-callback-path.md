# ADR 0100 — A secret callback path per central

- **Status**: accepted (2026-12-30)
- **Related**: [ADR 0002 — multi-CCU first-class](./0002-multi-ccu-first-class.md),
  [ADR 0094 — the CCU connection is go-hmrpc's](./0094-ccu-connection-owned-by-go-hmrpc.md)

## Context

A CCU's interface processes report every value to the callback URL the daemon
announced with `init`. The protocol carries no authentication. Until now the
XML-RPC route was `/RPC2/<central_name>`, and a daemon with a single central
answered on the bare root as well. The name is no secret, so any host that
reaches the port from an accepted address could report values and device
changes in the CCU's name. `callback.restrict_source_ips` limits the
addresses, but it is switched off where a NAT or a container network rewrites
them, and it always accepts loopback.

## Decision

1. **The route is a random segment.** Each central gets one of at least 128
   random bits (`crypto/rand.Text`). It goes to go-hmrpc as
   `ccu.Config.CallbackPathSecret`; the central's name and the bare root are
   answered 404.
2. **It is stored, in a table of its own.** The CCU keeps a registration per
   URL, so the segment must survive a restart. `callback_paths` (migration 069)
   is not part of the central's configuration: no config export, API answer
   or diagnostic report reads it; a backup of the database contains it. It is deleted with the central.
3. **It is stored in clear.** The CCU logs the URL and the callbacks cross the
   network unencrypted. Sealing it would protect nothing more, and a lost key
   would change the URL.
4. **There is no fallback to the name.** When the store cannot be read, a
   segment is drawn that is not kept, and the log says so without naming it.
5. **The old registration is released.** The daemon unregisters the URL with
   the central's name on every XML-RPC interface and records it once all of
   them answered; until then every start tries again. It uses the callback host
   and port of that start: a registration made under another host or port is
   not found. A version that stopped cleanly has done so itself; after
   a crash the registration would stay. Measured on an OpenCCU
   3.89.16.20261223: a registration left behind under the old URL was still
   called on rfd, HmIP-RF and VirtualDevices in the second of two 25-second
   windows although each call was answered 404, and no more after the release.

BIN-RPC (CUxD) has no path. There the source address stays the only protection.

## Better than the comparison, better than before, the right cut?

- **Comparison.** aiohomematic registers its callback server's bare address and
  tells centrals apart by the interface id, which is built from configured
  names. The CCU's WebUI has no callback receiver.
- **Before.** Knowing the central's name was enough; now a host has to read the
  CCU's log or the traffic.
- **Cut.** go-hmrpc owns the route and keeps the segment out of its logs. The
  daemon owns the value, because it owns the database and knows when a central
  is removed.

## Consequences

- A tool that posts to `/RPC2/<central_name>` stops working. That was never a
  supported interface.
- Restoring a database backup restores the segment; the next start registers
  it. Going back to an earlier version needs the backup from before the
  migration.
