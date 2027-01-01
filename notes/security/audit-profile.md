# Security audit profile

What a security audit of this repository starts from: who could attack, where
input enters, what already checks it, and how the code is cut into slices. It
is the input of the owner's `security-audit` method, which is shared by several
repositories and kept outside this one.

This page describes structure and assumptions. It never names an open finding;
a vulnerability is reported as [`SECURITY.md`](../../SECURITY.md) says. The
operator's view (authentication schemes, secrets at rest, known limitations) is
in [`docs/SECURITY.md`](../../docs/SECURITY.md) and is not repeated here.

## What is worth protecting

1. **Control of the house.** Writes that reach a device: locks, heating, the
   alarm system, programs.
2. **Stored credentials.** CCU, MQTT and OIDC credentials, API tokens, sessions,
   Matter fabric keys, the master key, and every backup that contains them.
3. **The host.** On a CCU the add-on and its self-update run as root
   (ADR 0057); in Home Assistant the add-on uses the host network.
4. **Availability and truth of the state**, above all for the alarm system: a
   forged or suppressed event is worse than a missing one.
5. **Personal data.** History, presence, device names, diagnostic reports.

## Attackers

| Attacker | Has | In scope |
|---|---|---|
| Device on the LAN | reaches every open port, can answer discovery requests | yes, the reference attacker |
| Web page in the operator's browser | requests with the browser's cookies or cached Basic credentials, DNS rebinding | yes |
| Viewer or operator account | a valid login with a lower role | yes |
| MQTT client | may publish to the broker | yes for parsing and resource use; control of devices is accepted, see below |
| Compromised or imitated CCU | sends callbacks and answers | yes for the daemon and its other centrals; that CCU's own devices are lost anyway |
| Content from outside | device names, backup archives, firmware files, release downloads, identity provider answers | yes |
| Whoever holds a copy of the data directory or a backup | files without the master key | yes |
| Administrator, root on the host | everything | no, but an administrator's input must not reach the host's shell |

## Entry points

| Entry point | Default | Protection | Code |
|---|---|---|---|
| REST, `:8119` `/api/v1` | on | auth chain, roles, CSRF, throttled password attempts | `internal/north/rest/router.go`, `internal/auth/` |
| Routes without login: login, OIDC, pairing, setup, `health`, `info` | on | the list `publicAPIRoutes` with a reason each | `tests/contract/rest_router_auth_walk_test.go` |
| `/app`, `/about`, `/health`, `/ui` | on | none, static or diagnostic by design | `internal/north/ui/` |
| WebSocket `/api/v1/events` | on | login, origin check, role per command | `internal/north/rest/ws/` |
| MCP `/mcp` | off; writes off separately | outside the REST router, so it builds its own chain: resolve, role, throttling | `mountMCP` in `cmd/openccu-loom/daemon_rest_mount.go` |
| Inbound webhook | off | operator identity or its own token | `InboundWebhookAuth` in `internal/north/rest/handlers/` |
| Matter pages `/api/v1/node` | on, answers "disabled" while the bridge is off | login, admin check, allowed hosts | `nodeUIHandler` in `internal/north/rest/router.go`, go-fabric-ui |
| Home Assistant ingress | on in the add-on | peer address in the Supervisor's network and an ingress header | `internal/auth/ingress.go` |
| openccu-lite shell session and box token | off in the daemon, on in the openccu-lite add-on (ADR 0079, 0080) | checked against the box | `internal/auth/occulite.go`, `internal/auth/occulitebox/` |
| XML-RPC callback `:8120` | on, all interfaces | none in the protocol; `restrict_source_ips` (on by default), connection limit; device reports are checked against listDevices (`callback_inventory.go`) | `cmd/openccu-loom/callback_receiver.go`, go-hmrpc |
| BIN-RPC callback `:8129` | on, all interfaces | the same | the same |
| MQTT commands | with MQTT | the broker's authentication and ACLs only | `internal/north/mqtt/command_subscriber.go` |
| Matter | off | the Matter protocol | go-fabric; `cmd/openccu-loom/daemon_matter.go` |
| Discovery answers (SSDP, mDNS) | during a search | none; the answer names the address that is then fetched | `internal/north/discovery/` |
| Uploads: backup, device firmware, certificate, configuration import | on | operator or administrator role, size limits | `internal/north/rest/handlers/`, `internal/devicefirmware/`, `internal/backup/sbk/` |
| Restore from the command line | manual | size limits per entry | `cmd/openccu-loom/backup.go` |
| Remote add-on `:8234` | separate add-on | ingress; holds tokens of other instances | `cmd/openccu-loom-remote/`, `internal/remoteproxy/` |

## Outbound connections

| To | Worth checking | Code |
|---|---|---|
| CCU, openccu-lite box | TLS is optional; ReGa scripts are built from text | `internal/client/`, `internal/client/rega/` |
| MQTT broker | TLS verification can be turned off | `cmd/openccu-loom/daemon_north.go` |
| OIDC provider | discovery, keys, token exchange | `internal/auth/oidc/` |
| Webhook target, InfluxDB, OTLP | address chosen by the administrator | `internal/north/webhook/`, `internal/north/measurements/`, `internal/observability/` |
| GitHub releases | the archive is installed as root on a CCU | `internal/addonupdate/` |
| eQ-3 firmware server | the file is handed to the CCU | `internal/devicefirmware/` |

## Expected from libraries

An audit of the library confirms or rejects these; an audit here checks that the
daemon does not turn them off. The version is the one in `go.mod`.

| Module | Expectation |
|---|---|
| go-hmrpc | Every message is limited in size and nesting before memory is allocated. A slow or broken peer costs one connection, not the listener. A malformed message never panics. |
| go-hmrpc | `PeerAllowlist` acts before the first byte is parsed; `MaxConnections` holds per listener. An empty prefix list admits every peer, so the daemon must never report one. |
| go-mqtt | Packet sizes and queues are limited. TLS verifies the server unless told otherwise. |
| go-hamqtt | Topic segments made from names cannot leave their place in the topic. |
| go-fabric | Commissioning, sessions and access control follow the specification; keys reach the store only through the sealing port. |
| go-fabric-ui | Admin routes check role, host and origin themselves. No page inserts device or controller names as HTML. |
| go-openccu-data | Embedded data only, no input at run time. |

## Checks that already run

| Check | Covers | Does not cover |
|---|---|---|
| `TestEveryAPIRouteRequiresAuthOrIsListedPublic` | an anonymous request against every `/api/v1` route | routes outside `/api/v1`, MCP included |
| `TestRESTRouteTiersMatchOpenAPIScopes` | the role gate of each route against the specification | whether the specified role is the right one; routes with their own gate |
| `TestEveryRegisteredWSCommandIsClassified` | every WebSocket command is classified as a write with a role or as read-only | whether the classification is right |
| `TestNoSlogAnySecretStruct`, `RedactingHandler` | whole configuration structs in logs; known key names | a secret inside an error text or under another key |
| `TestSPASecretPlaceholderMatchesHandler` | the masked placeholder is not saved | |
| gosec (`make lint`) | `internal/`, `pkg/` | all of `cmd/` and all tests, excluded in `.golangci.yaml` |
| CodeQL, Go | data flow in Go | the SPA |
| govulncheck, `npm audit`, Trivy | known vulnerabilities in dependencies and the image | our own code |
| gitleaks | secrets in the history | |
| Fuzzing | `FuzzParseGroupList`, `FuzzParamValueFromWire`, `FuzzParseCombinedParameter` | archives, firmware files, ReGa answers, WebSocket frames, MQTT payloads |

## Accepted by decision

Not findings. An audit may question a decision, and then says so.

| Decision | Recorded in |
|---|---|
| Who may publish on the broker may control devices, arm the alarm and restart the daemon | [`mqtt-topic-schema.md`](../../docs/mqtt-topic-schema.md), ADR 0052 |
| Plain HTTP by default; REST rate limit off by default | `docs/SECURITY.md` |
| With `restrict_source_ips` off (NAT, container network) the callback listeners accept every source, because the CCU protocol has no authentication; a peer can then forge values | `newCallbackAllowlist` in `cmd/openccu-loom/daemon_helpers.go` |
| Without a master key, configuration secrets other than CCU passwords are stored in the clear | `docs/SECURITY.md`, ADR 0027 |
| Three roles, no rights per device; every viewer reads everything the read routes serve | ADR 0051 |
| The add-on update trusts the project's GitHub releases; checksum, no signature | ADR 0057 |
| Ingress users become administrators because the panel is for Home Assistant administrators only | ADR 0044 |
| An administrator may bind a key of a virtual remote to an alarm action through the REST API; the picker does not offer them, because their addresses are the same on every CCU | `internal/alarm/candidates.go` |
| An open web interface counts as use of an openccu-lite session, because its pages load data at intervals, as the shell of the box does; only the daemon's own check does not | ADR 0079, amendment of 2026-12-31 |
| The BIN-RPC callback listener has no share per address: CUxD opens a connection per event and does not repeat one that is refused | `cmd/openccu-loom/callback_receiver.go` |
| Matter certificates, IDs and ACLs stay readable in the database | ADR 0092 |

## Slices

In this order. The topic letters are those of the method's catalogue: A
authentication, B authorization, C sessions and browsers, D network position, E
parsers, F injection, G files, H outbound, I secrets, J concurrency, K supply
chain, L MQTT.

| # | Slice | Files | Topics | Last audit |
|---|---|---|---|---|
| 1 | Login, sessions, tokens, OIDC | `internal/auth/`, auth handlers | A, C, J | 2026-12-30, 20c01d706 |
| 2 | Roles on every write path | REST router, `ws/commands*.go`, `internal/north/mcp/`, webhook | B, J | 2026-12-30, 20c01d706 |
| 3 | Trusted headers and proxies | ingress, openccu-lite SSO, `forwardedHost`, WebSocket origin, `internal/remoteproxy/` | C, D | 2026-12-30, 20c01d706 |
| 4 | First run and pairing | setup and pairing handlers, `cmd/openccu-loom/lite_addon_onboard.go` | A, D, H | 2026-12-30, 20c01d706 |
| 5 | Callbacks and CCU answers | callback receiver, `internal/central/adapter/`, `internal/client/` | D, E, J | 2026-12-30, 20c01d706 |
| 6 | ReGa scripts and the CCU's web pages | `internal/client/rega/`, `internal/client/backends/` | F, H | 2026-12-30, 20c01d706 |
| 7 | Archives and uploads | `cmd/openccu-loom/backup.go`, `internal/backup/`, `internal/devicefirmware/`, upload handlers | E, G | 2026-12-30, 20c01d706 |
| 8 | Secrets and exports | `internal/secret/`, `internal/configstore/`, configuration export, `internal/diagnostics/`, logs | I | 2026-12-30, 20c01d706 |
| 9 | MQTT commands and the alarm | `internal/north/mqtt/`, `internal/alarm/` | E, F, L | 2026-12-30, 20c01d706 |
| 10 | Outbound requests and discovery | the outbound table above, `internal/north/discovery/` | H | 2026-12-30, 20c01d706 |
| 11 | SPA | `assets/ui/src/` | C, F | 2026-12-30, 20c01d706 |
| 12 | Delivery | `.github/workflows/`, `packaging/`, `internal/addonupdate/` | K | 2026-12-30, 20c01d706 |

Matter itself is audited in go-fabric, go-fabric-server and go-fabric-ui with
their own profiles. This repository checks only how it uses them.
