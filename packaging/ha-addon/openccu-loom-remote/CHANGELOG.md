<!--
Home Assistant renders this file as the add-on changelog in its UI.
Keep entries condensed; the full history lives in the repository's
top-level CHANGELOG.md. Newest version first.
-->

# 0.131.0

- **Version follows OpenCCU-Loom 0.131.0.** Nothing changes in this add-on.

# 0.130.0

- The add-on is built on Alpine 3.24.
- **Version follows OpenCCU-Loom 0.130.0.**

# 0.129.0

- **Check before the update: an instance with an `http://` address needs
  `allow_http: true`** in the add-on's configuration. Until it is set, the add-on
  does not connect to that instance and shows what to do. Better: switch HTTPS on
  in the instance and enter its `https://` address.
- **The add-on answers only Home Assistant.** Other add-ons and programs on the
  host get 403.
- **Home Assistant's cookies, user name and user id are no longer passed on** to
  the remote instances. A login server in front of an instance gets no cookies
  either; use an API token there.
- A pairing that was cancelled leaves no token behind.
- The add-on is built on Alpine 3.23.
- **Version follows OpenCCU-Loom 0.129.0.** An instance that is updated to 0.129.0
  tightens several defaults, see its changelog.

# 0.128.0

- **Version follows OpenCCU-Loom 0.128.0**: an optional daily search for newer
  device firmware at eQ-3, and MQTT entities named after their channel.

# 0.127.0

- **Version follows OpenCCU-Loom 0.127.0**: device firmware files can be
  managed on the Firmware page and fetched from eQ-3.

# 0.126.0

- **Version follows OpenCCU-Loom 0.126.0**: the Matter bridge opens for pairing
  only on request, and thermostats show heating as soon as it starts, also from
  linked actuators.

# 0.125.2

- **Version follows OpenCCU-Loom 0.125.2**: an HmIP-eTRV-2 I9F takes the name of
  its device, also if the channel names on the CCU lack the suffix.

# 0.125.1

- **Version follows OpenCCU-Loom 0.125.1**: new direct links can be created
  again with the suggested description, the CCU's gas and IEC counters of an
  HM-ES-TX-WM have the right unit, and pairing with an iPhone is fixed for one
  case.

# 0.125.0

- **Version follows OpenCCU-Loom 0.125.0**: MAX! thermostats on Homegear get
  their climate entity, and the MQTT `info` topic of a device carries the
  channel names.

# 0.124.0

- **Version follows OpenCCU-Loom 0.124.0**: a burglary during a smoke alarm
  raises its own alarm, a silent panic stays hidden, a mode change of an armed
  zone needs the code, wired BidCos devices are found with a search, and the
  audit log records every login and change. Read the notes of the
  OpenCCU-Loom changelog before you update the daemon.

# 0.123.0

- **Version follows OpenCCU-Loom 0.123.0**: fixes for HmIP dimmers, start
  values and the HmIP-RCB1 battery, and an updated Matter bridge. Take a
  backup of the daemon before updating it; see the OpenCCU-Loom changelog.

# 0.122.0

- **Version follows OpenCCU-Loom 0.122.0**: issues from diagnostic reports
  go through the issue form, with a title that tells reports apart and the
  public JSON report saved to attach; see the OpenCCU-Loom changelog.

# 0.121.0

- **Version follows OpenCCU-Loom 0.121.0**: diagnostic reports that prove
  a CCU diagnosis, reports of why a write did not take effect, and Matter
  reports with the CCU's side; see the OpenCCU-Loom changelog.

# 0.120.0

- **Version follows OpenCCU-Loom 0.120.0**: diagnoses that say why a CCU
  cannot be reached and who has to act; see the OpenCCU-Loom changelog.

# 0.119.0

- **Version follows OpenCCU-Loom 0.119.0**: Matter diagnostic reports, a
  Features page, the system update offered on OpenCCU only, and unknown
  Logic values on openccu-lite read as unknown; see the OpenCCU-Loom
  changelog.

# 0.118.0

- **Version follows OpenCCU-Loom 0.118.0**: system variables changed
  while the daemon was down get a closer change time; see the
  OpenCCU-Loom changelog.

# 0.117.0

- **Version follows OpenCCU-Loom 0.117.0**: system variables show when
  their value last changed; see the OpenCCU-Loom changelog.

# 0.116.0

- **Version follows OpenCCU-Loom 0.116.0**: a per-device "last seen" time
  on MQTT and Home Assistant, one time per CCU report, and large device
  lists from the CCU arrive again; see the OpenCCU-Loom changelog.

# 0.115.0

- **Version follows OpenCCU-Loom 0.115.0**: updated Homematic and MQTT
  libraries and Matter bridge on go-fabric 0.38.2; see the OpenCCU-Loom
  changelog.

# 0.114.0

- **Version follows OpenCCU-Loom 0.114.0**: device firmware changes reach
  WebSocket clients right away, and the Matter bridge runs on go-fabric
  0.37.0; see the OpenCCU-Loom changelog.

# 0.113.0

- **Version follows OpenCCU-Loom 0.113.0**: the Matter bridge runs on
  go-fabric 0.36.0 and go-fabric-ui 0.20.0; see the OpenCCU-Loom
  changelog.

# 0.112.2

- **Version follows OpenCCU-Loom 0.112.2**: bulk changes on an openccu-lite
  box are applied without re-reading all of its metadata; see the
  OpenCCU-Loom changelog.

# 0.112.1

- **Version follows OpenCCU-Loom 0.112.1**: the central dialog offers the
  system-variable and program options for an openccu-lite central with the
  Logic add-on; see the OpenCCU-Loom changelog.

# 0.112.0

- **Version follows OpenCCU-Loom 0.112.0**: the connection to the CCU runs
  on go-hmrpc, hub entities keep their ids across a hardware move, system
  variables and programs arrive on openccu-lite, and a broker password
  containing `@` is no longer partly logged; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.111.0

- **Version follows OpenCCU-Loom 0.111.0**: the device editor inside Home
  Assistant edits and adds direct links, and shutters and blinds on the
  group channel follow their position again; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.110.0

- **Version follows OpenCCU-Loom 0.110.0**: no events are missed after the
  daemon restarts, RF dimmers with virtual channels show each channel's own
  level, and the Matter bridge runs on go-fabric 0.30; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.109.1

- **Version follows OpenCCU-Loom 0.109.1**, whose device editor inside
  Home Assistant's Homematic panel now follows Home Assistant's theme and
  dark mode; see the OpenCCU-Loom changelog. The proxy itself is unchanged.

# 0.109.0

- **Version follows OpenCCU-Loom 0.109.0**, which binds device routes to one
  CCU, stops repeating a command whose reply was lost and brings Matter
  back into the menu behind this add-on; see the OpenCCU-Loom changelog.
  The proxy itself is unchanged.

# 0.108.0

- **Version follows OpenCCU-Loom 0.108.0**, which seals the Matter
  bridge's credentials in its database, can erase the bridge without a
  restart and fixes cover commands on group channels; see the
  OpenCCU-Loom changelog. The proxy itself is unchanged.

# 0.107.1

- **Version follows OpenCCU-Loom 0.107.1**, which refuses a sound whose
  repeat count the MP3 player cannot take instead of playing it with the
  previous count; see the OpenCCU-Loom changelog. The proxy itself is
  unchanged.

# 0.107.0

- **Version follows OpenCCU-Loom 0.107.0**, which lets lights fade over a
  transition on every plane and sends sub-second ramp and on-times to the
  device as set; see the OpenCCU-Loom changelog. The proxy itself is
  unchanged.

# 0.106.2

- **Version follows OpenCCU-Loom 0.106.2**, which stops an interface a
  CCU no longer has from raising an error warning and answers the CCU's
  virtual-device confirmation call; see the OpenCCU-Loom changelog. The
  proxy itself is unchanged.

# 0.106.1

- **Version follows OpenCCU-Loom 0.106.1**, which keeps HmIP devices
  reporting their state on OpenCCU 3.89.14 and notices a lost CCU
  interface sooner; see the OpenCCU-Loom changelog. The proxy itself is
  unchanged.

# 0.106.0

- **Version follows OpenCCU-Loom 0.106.0**, which adds effects for
  signal lights and an installation id in the daemon's network
  announcement; see the OpenCCU-Loom changelog. The proxy itself is
  unchanged.

# 0.105.0

- **Reach OpenCCU-Loom on an openccu-lite box without port 8119.** Point
  an instance at `https://<box>/addons/loom` and press "Pair with box":
  approve the shown code in the box's web interface, and the add-on keeps
  the token (operator role) in its own data. A token in the options still
  wins and remains the way to admin rights (a Full-access box token).
- **The box's login no longer loops.** The panel explains how to get
  through it, and a tile whose credential is refused shows "Login
  required".

# 0.104.1

- **Version follows OpenCCU-Loom 0.104.1**, which fixes the move of a
  central to openccu-lite and applies an edit to a running central on
  save; see the OpenCCU-Loom changelog. The proxy itself is unchanged.

# 0.104.0

- **Version follows OpenCCU-Loom 0.104.0**, which changes the CCU
  add-on on an openccu-lite box; see the OpenCCU-Loom changelog. The
  proxy itself is unchanged.

# 0.103.0

- **Version follows OpenCCU-Loom 0.103.0**: MQTT sub-devices become
  Home Assistant child devices (needs Home Assistant 2026.11), and a
  CCU central can be switched to openccu-lite; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.102.1

- **Version follows OpenCCU-Loom 0.102.1**, which fixes the start of
  the CCU add-on on an openccu-lite box; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.102.0

- **Version follows OpenCCU-Loom 0.102.0.** The daemon behind the proxy
  gains a readable Projection tab and a fix for centrals added with
  automatic detection; see the OpenCCU-Loom changelog. The proxy itself
  is unchanged.

# 0.101.0

- **Version follows OpenCCU-Loom 0.101.0.** The daemon behind the proxy
  gains a Projection tab in the device detail; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.100.0

- **Version follows OpenCCU-Loom 0.100.0.** The daemon behind the proxy
  no longer stores measurements or draws charts, and its Overview,
  Favorites, Diagrams and Energy views are gone; see the OpenCCU-Loom
  changelog. The proxy itself is unchanged.

# 0.99.0

- **Matter: a Topology tab** draws the bridge as a graph — the bridged
  devices on one side, the paired controllers and their connections on the
  other.
- **Matter: a misnamed mDNS interface is logged at start.** With
  `north.matter.mdns_interfaces` set, a name the host does not have, a
  filtered container bridge or an interface without an address appears in
  the add-on log once the bridge is up.
- **Matter stack go-fabric 0.21** and **Matter pages from go-fabric-ui 0.9**;
  removing a controller or resetting the bridge finishes within a bounded
  time.

# 0.98.0

- **Matter: choose the network interfaces the bridge announces on.** The new
  expert option `north.matter.mdns_interfaces` (Config UI, Matter) limits
  the bridge's network announcements to the named interfaces. Empty keeps
  every interface, as before. Useful when the host is attached to two
  networks and a controller picks up the wrong address.
- **Matter stack go-fabric 0.19.1**, with its own mDNS responder: records
  expire within two minutes once the bridge is gone, and the bridge announces
  again when the host's addresses change.
- **Matter pages from go-fabric-ui 0.8**: every endpoint has its own page
  with its clusters and recent events, the Status tab shows the bridge's
  configuration, and Diagnostics can make the bridge announce itself again
  at once.

# 0.97.3

- **No surplus entities after an add-on restart.** While the add-on was
  starting, a Homematic(IP) Local that was already running could read devices
  whose visibility rules were not yet applied and create entities for
  maintenance parameters, duplicate channel switches and the like; after the
  next Home Assistant restart those stayed behind as unavailable orphans.
  Devices are now handed out only once they are complete. Remove the orphans
  once (Settings → Devices & services → Entities, filter "unavailable"); they
  do not come back. The matching client fix is tracked in
  openccu-loom-client#236.

# 0.97.2

- **Service messages show the CCU's text.** A sabotage of a classic Homematic
  window contact read `ERROR-7` in Home Assistant and over MQTT; it reads
  "Sabotage" now, like in the CCU. Acknowledging or suppressing such a message
  works as before.
- **API clients:** REST API 15.7.0. `ServiceMessage` gains the optional
  `value` and `value_text`; the MQTT service-messages rows gain
  `display_name`, `value` and `value_text`. Nothing else changes.

# 0.97.1

- **Glass wall thermostats: the heating schedule has its own id.** Since
  0.97.0 the heating schedule and the switch schedule of an HmIP-WGT or
  HmIP-WGTC had the same id, so Home Assistant could show only one of them.
  The heating schedule now has its own id; every other schedule keeps its id.
- **API clients:** REST API 15.6.0. The `unique_id` of the heating schedule of
  these devices changes; nothing else does.

# 0.97.0

- **New device profiles:** thermostats HmIP-WT, KW-STATH and KW-UKETRV, dimmers
  HmIP-WUA, ELV-SH-WUA and HmIP-UDI-PB2, and the wired glass wall thermostats
  HmIPW-WGT and HmIPW-WGTC. None of them was tested on a real device.
- **Glass wall thermostats show both week programs:** the heating schedule and
  the switch schedule of an HmIP-WGT or HmIP-WGTC.
- **Timed switch-on:** a light can be switched on for a set time, and the light
  switches itself off after that time. A switch that is already on is no
  longer switched again by `turn_on`, and `turn_off` drops an on-time that was
  stored for the next switch-on.
- **Fixes:** opening an HmIP-DLD latch is no longer reported as locking. Matter
  colour lights compute the same colours on arm64 as on amd64. HmIP-BDT-I uses
  channel 5 for its light. HmIPW-DRS4, HmIP-LSC, HmIP-WGT and HmIP-WGTC no
  longer get channels or groups they do not have. HmIP-WSM valves on firmware
  1.4.12 open for the set time. Week-program targets on HmIP-WGT, -WGS,
  -SMO230 and -WKP switch the right output. HmIP-DLP reports a jammed lock as
  its own entity.
- **Matter stack go-fabric 0.16.0** with the security fixes of its review.
- **API clients:** REST API 15.5.0. It adds the capability `cdp.bounded_on.v1`
  and `seconds` on the light operations, the `device` filter on
  `GET /schedules` and the add-on update settings. All of it is additive.

# 0.96.0

- **Matter: specification level and controller profile.** Two new expert
  options, both empty by default. `north.matter.spec_level` caps what the
  bridge serves at one Matter specification level; a device type the level
  does not know is not exposed (below 1.5.1 a garage drive stays off
  Matter). `north.matter.controller_profile` names the controller the
  bridge is paired with; `apple-home` logs a warning for the thermostat
  week programs. Both take effect after a restart.
- **Matter: see what the bridge serves.** The status page shows the
  specification level, the controller profiles and the enabled features
  ahead of matter.js. A new Surface tab lists, per endpoint, the device
  types and clusters served, every policy decision, the withheld elements
  and the surface changes since the start.
- **Matter: controllers re-read a changed device by themselves.** When a
  device's Matter surface changes, for example after one of these options
  changed, the bridge raises its configuration version, so a paired
  controller reads the device again. A bridged device without a name
  serves its Descriptor again.
- **Matter selection page:** items that cannot be exposed are hidden; a
  toggle above the list brings them back with their reason.
- **Matter:** endpoint numbers left over from the button layout before
  0.33.0 are freed on the first sync after the start. Endpoints that are
  only hidden or switched off keep their number.
- **API clients:** REST API 15.2.0 (`GET /node/surface`, a `surface`
  object in `GET /node/status`) and WebSocket API 2.1 (the broadcast
  `node.surface_changed`). Both are additive.

# 0.95.0

- **Thermostat options split in two (Matter).** With the 0.94.0 option
  `north.matter.thermostat_schedules` on, Apple Home loaded no data and a
  new pairing failed. The heating state and the AUTO/manual hold now have
  their own expert option, `north.matter.thermostat_hold_and_running_state`;
  `thermostat_schedules` serves only the week programs. Both stay off by
  default. Switching either can make Apple Home need the bridge paired
  again. If you had `thermostat_schedules` on and Apple Home stopped
  working: switch it off, restart, and pair the bridge again.
- **API clients:** REST API 15.0.0. The WebSocket envelope's `kind` is now
  a named type (`WsEnvelopeKind`); the JSON on the wire is unchanged. Only
  generated clients that imported the old numbered type need an update.

# 0.94.0

- **Matter pages from go-fabric-ui.** Status, Pair, Fabrics, Selection,
  Endpoints and Diagnostics are now the shared pages of go-fabric-ui; the
  Matter library is at go-fabric v0.14.0. Nothing needs to be re-paired.
- **Thermostat week programs over Matter (experimental, off by default).**
  With the expert option `north.matter.thermostat_schedules`, an HmIP
  thermostat also tells Matter whether it is heating, whether it follows
  its week program (AUTO) or holds a setpoint (manual), and offers its
  week programs: a controller can switch the active one and edit them,
  and an edit is written to the CCU. Apple Home and Google Home are not
  verified with it yet.
- **Matter endpoint numbers stay.** A device keeps its number while it is
  hidden, unexposed or its CCU is still loading; only a device deleted on
  the CCU gives its number up.
- **MQTT over TLS with your own CA.** `north.mqtt.tls_ca_file` verifies
  the broker against a CA bundle (the add-on maps `/ssl` read-only);
  `north.mqtt.tls_insecure_skip_verify` turns verification off.
- **The operating lock** of thermostats and keypads no longer shows up as
  a lock tile in the UI, and on Matter its name says it is the button lock.
- **API clients:** the REST Matter routes moved from `/api/v1/matter/*`
  to `/api/v1/node/*` (REST API 14.1.0) and the WebSocket `matter.*`
  events are now `node.*` (WebSocket 2.0). Clients using them need an
  update.

# 0.93.0

- **Matter bridge on go-fabric v0.10.2.** The bridge now runs on the
  Matter library's node facade and device kit: every device profile
  describes its clusters, the library builds and serves them. Nothing
  changes on the wire and nothing needs to be re-paired.
- **Colour lights get a white slider.** An HmIP-RGBW in colour mode and
  the HM-LC-RGBW-WM now accept a colour temperature from Apple Home and
  Google Home; the white asked for becomes the nearest hue and
  saturation.
- **Endpoint numbers per CCU.** A CCU still loading keeps its Matter
  endpoint numbers while a loaded one releases the numbers of devices
  that are gone; removing a CCU releases its numbers once.
- **Exposable list.** Parameters that can never be a Matter device no
  longer appear as blocked rows.
- **Commissioning window.** Opening one is refused with "no bridged
  devices" while the bridge has not assembled its devices yet.
- **Database:** a migration adds the tables the Matter library keeps for
  thermostat presets and door-lock users, credentials and schedules.
- **Fixed: an HM-Sec-Key reporting a jam reaches the controller.** The
  lock's error state is what marks it jammed, but a change of it was not
  reported until some other value of the lock changed.

# 0.92.2

No changes to the proxy. The daemon release updates the Matter library
to go-fabric v0.7.3 (REST API 13.9.1, unchanged).

# 0.92.1

No changes to the proxy. The daemon release fixes the device list's
"last refreshed" time and updates the Matter library to go-fabric v0.7.0
(REST API 13.9.1, unchanged).

# 0.92.0

No changes to the proxy. The daemon release moves more of the Matter
bridge into go-fabric v0.5.4 and stops a broken vendor attestation chain
from pairing new controllers (REST API 13.9.1).

# 0.91.1

No changes to the proxy. The daemon release gives the fixed-colour lights
a colour picker over Matter and moves the source code to the Apache
License 2.0 (REST API 13.9.0, unchanged).

# 0.91.0

No changes to the proxy. The daemon release rebuilds the Matter bridge on
go-fabric v0.4.0 and adds a per-device "last refreshed" time (REST API
13.9.0, additive).

# 0.90.0

**Security update:** the proxy is built with Go 1.27.2, which fixes
vulnerabilities in the Go standard library's HTTP, HTTP/2 and TLS code;
update soon. The daemon release makes direct links and device
configuration look like the CCU's (REST API 13.7.2, unchanged).

# 0.89.0

No changes to the proxy, which does not carry MQTT. The daemon release
moves its MQTT topics and payloads to the mqtt-smarthome 2.0 layout
(REST API 13.7.2).

# 0.88.0

No changes to the proxy. The daemon release holds newly paired devices
until they are accepted and released (REST API 13.7.1).

# 0.87.0

No changes to the proxy. The daemon release moves pairing to the device
list, follows what an openccu-lite system can do in its Config UI and
handles encrypted openccu-lite backups (REST API 13.5.4).

# 0.86.1

No changes to the proxy. The daemon release corrects the API description
that client programs are generated from and reports REST API 13.5.3.

# 0.86.0

No changes to the proxy. The daemon release lets clients read where a
daemon runs and which login paths it accepts, and reports REST API 13.5.1.

# 0.85.0

No changes to the proxy. The daemon release moves its development and test
simulator to godevccu and reports REST API 13.4.0.

# 0.84.1

No changes to the proxy. The daemon release lets programs pair with the
daemon again: the pairing request was refused by its CSRF guard.

# 0.84.0

No changes to the proxy. The daemon release lets programs reach it
through an openccu-lite box with a box API token, shows the CCU serial
to operators, and is built with Go 1.27.1.

# 0.83.0

No changes to the proxy. The daemon release adds the device
administration suite (strict configuration writes with read-back
reports, multi-apply, config repair, BidCos-RF radio management) and —
on openccu-lite boxes — serves the Config UI through the box's own web
server with box-login single sign-on.

# 0.82.0

No changes to the proxy. The daemon release embeds the device pictures
(openccu-lite systems show them too), lets an add-on installed on an
openccu-lite system set the local system up by itself, and turns the
add-on's ports into switches on that system's Addons page.

# 0.81.0

No changes to the proxy. The daemon adds client token pairing — approve
a six-digit code instead of pasting a token — and validates a central's
address wherever it is entered.

# 0.80.1

No changes to the proxy. The daemon release fixes OpenCCU-Loom running as an
add-on directly on an openccu-lite system.

# 0.80.0

No changes to the proxy itself. The daemon adds a Licenses page and operator
warnings with per-user silences (REST API 12.2.0, nothing breaking). The main
add-on's changelog describes it in full.

# 0.79.0

No changes to the proxy itself. The daemon can now connect to openccu-lite
systems as well as to CCUs, hides what a system cannot do with the reason,
and its REST API moves to 12.0.0 (room and function creation answers its id
as a number). The main add-on's changelog describes it in full.

# 0.78.1

No changes to the proxy or the daemon. Documentation and tooling only: the
rollback procedure for `north.mqtt.discovery_bundles` shipped in 0.78.0 could
not be executed, and `script/clean-mqtt-discovery.sh` could not clear device
bundles. Both are fixed, and the option is documented for the first time. The
main add-on's changelog describes it in full.

# 0.78.0

No changes to the proxy itself. The daemon changes how it turns a name
carrying a non-German accent, or a double underscore, into a Home Assistant
identifier — one rule instead of two, which fixes a case where "Café" and
"Caf" collapsed into a single entity. Entities keep their history and their
ids; affected device cards are re-created and need their area re-applied. The
main add-on's changelog describes it in full.

The daemon also starts putting its `topic_base` into the Home Assistant
discovery topics and into the identity of its alarm, Security & Safety and
Add-on Update entities, which affects you only if you changed that setting away
from `openccu-loom`. It stops two daemons on one broker overwriting and
deleting each other's entities. Device and CCU entities keep their history, ids
and device cards; those three groups are re-created and need their automations
re-pointed. Clearing the old topics is now a setting you turn on for one start
rather than something that happens by itself. The main add-on's changelog has
the details and the reason.

# 0.77.0

No changes to the proxy itself — the version follows the daemon so the two
add-ons stay in step. What 0.77.0 changes is the Config UI this add-on gives
you access to: every page now shares one frame, title and tab strip, links and
schedules became sortable tables like the device list, and a sort you pick is
remembered. The main add-on's changelog describes those in full.

# 0.76.0

No changes to the proxy itself — the version follows the daemon so the two
add-ons stay in step. What 0.76.0 changes is the Config UI this add-on gives
you access to: the device list and the channel view became sortable, filterable
tables, and MASTER/LINK writes are now shown for review before they are sent.
The main add-on's changelog describes those in full.

# 0.75.0

Fixed: two repo-wide defect audits, every finding closed. The ones you may
have felt: Matter multi-admin never worked (the AdministratorCommissioning
cluster had no window controller, so a second controller was always told
BUSY; a controller keeps its admin rights after commissioning now). A CCU
whose callback endpoint could not be announced at boot stayed "connecting"
forever while every read and write worked; it now comes up in read-through
mode and says so. HmIP-DLD/DLP door locks got one random profile per boot.
HM-CC-TC "heat" drove the setpoint to 30 °C, and no thermostat ever reported
"off". The MP3P LED wrote timer parameters the channel does not carry. A
weekly-program slot switched the wrong channel on ordinary HmIP devices, and
the channel-lock editor with it. Leaving away mode writes what the CCU
expects. A device unpaired while the daemon was down is no longer a ghost
after restart. Alarm chirps on a shared siren channel no longer cut a live
alarm; an MP3P chirp output no longer degrades alarm health. MCP writes
honour the channel lock. A hot MQTT reload with an unchanged client id no
longer fights itself. TLS certificates reload on file change. Backup never
mints a master key silently. Non-Latin-1 text in a value is refused with a
clear message instead of an opaque RPC error.

Added: `north.rest.auth.session_idle_timeout` — sessions idle longer than
this are dropped even while the absolute lifetime has room. Empty keeps the
previous single-lifetime behaviour.

Changed: REST API version 11.1.0 (additive). Config import and paramset copy
now pass the same edit lock as a direct MASTER write; `PUT …/paramsets/LINK`
is refused (LINK is written per peer); the OIDC callback redirects with 303.

# 0.74.0

Added: read/write selection lists and the MP3P sound player now appear in the
Matter bridge. A selection list reaches a Matter controller as a mode select
carrying your CCU's own options, and the sound player as a speaker with volume
and an audible/silent switch. Neither had any Matter representation before.
Selection lists that can only be written, or only read, stay out: a mode a
controller cannot change, or one that can only echo the last write, is not
honestly a mode select.

Added: a true/false reading the daemon does not recognise by name now reaches
Matter as a contact sensor instead of disappearing. Previously any boolean
nobody had classified was dropped while building the bridge — not refused, not
logged, and indistinguishable from a device that has no such state. Device
housekeeping flags stay out on purpose; reachability already reaches a
controller by its own route.

Fixed: three Matter issues in the bridge stack. A session whose fabric could
not be identified was read as "still commissioning" and passed the access
check; a pairing window opened during commissioning could be completed by an
already-paired controller, aborting the administrator who opened it; and a
certificate whose validity window overflowed the date conversion was accepted.
This add-on was not exposed to the first two, and all three now hold in every
configuration.

# 0.73.0

Fixed: MQTT published `ch3`-style markers where you had named a channel on the
CCU. Only devices with several primary channels were affected, and only on
MQTT — the REST API, the web UI and the daemon's own model showed your label
all along. Those entities change their displayed name with this update. Their
`entity_id` does not move, so automations keep working; a channel discovered
for the first time after the update takes its id from the new name.

Fixed: in the alarm policies view, two of the three "require code to silence"
switches were stored and then ignored. Only the one for MQTT ever had an
effect — a keypad or remote press is already authenticated by its slot or
binding and carries no code that could be typed, and a keypad press never
reaches the silence action at all. If you had switched on either of the other
two, you were shown a protection that was not there. Check that view if you
relied on it.

Fixed: every un-ignore pattern this project documented was one the parser
refuses. The reference config, the concept document and the field's own help
text taught `MODEL:CHANNEL:PARAMETER`; what actually works is a bare
`PARAMETER` — matching that parameter on any model and channel — or the fully
qualified `PARAMETER:PARAMSET@MODEL:CHANNEL`. The documentation now says so.
If a parameter you un-ignored never appeared, this is why.

Fixed: raising the history rollup lag could delete raw history that had never
been folded into hourly values, permanently and without a message. It affected
installations whose retention sat between the two settings. The two now move
together.

Fixed: the firmware download endpoint reported success for a request the CCU
never received — the action it posted does not exist on the CCU. It now uses
the CCU's own firmware download, which takes no parameters: a supplied URL is
accepted and ignored. A success answer now means the CCU reported the download
worked.

Also fixed: telling the CCU that a channel's value is in use is a write, not a
read — it creates or removes the direct link between the channel and this
daemon. It is treated as one now.

Removed: two internal helpers that nothing called. No effect on a running
installation.

# 0.72.2

Fixed: on some devices a schedule switch point acted on a different channel
than the one selected. The daemon worked out the channel position itself
instead of reading the numbering the CCU uses, and the two only agree when a
device numbers its switchable channels straight through from the first one.
Devices that skip numbers — several lock, wall-switch and window models do —
were affected. The channel is read from the device now.

If a schedule of yours appeared to act on the wrong channel, it will act on the
one you picked after this update. Schedules on unaffected devices are unchanged,
and nothing needs to be re-entered.

Also fixed: where the channel numbering cannot be determined at all, the target
channel is left untouched on write rather than set to a guess.

# 0.72.1

Nothing you will notice, and that is the honest summary.

A CUxD value sent over BIN-RPC could differ from what the CCU firmware itself
writes, by about a ten-billionth of a unit on negative numbers. Too small to
change what any device does; corrected anyway, because there was no reason to
differ from the firmware. Four further rules about lock and window devices were
re-checked against the CCU's own sources and came back confirmed — the rules
were already right, only their justification pointed at the wrong place.

Also fixed: two internal release checks that had never actually run. No effect
on a running installation.

# 0.72.0

Schedules gain a value they were missing: a switch point the device holds
permanently. The CCU's own weekly-program editor calls it "Dauerhaft"; until
now this daemon reported it as an empty duration, so a client could not tell a
slot that never expires from one carrying no duration at all, and had no way
to set one. Both are distinct now.

Two CCU communication fixes, both invisible until they bit: creating a plain
BOOL, FLOAT or ENUM system variable failed, and so did every enum variable
creation, because five calls sent argument names the CCU does not declare. A
second family of calls addressed device links with keys the CCU rejects the
same way. If either had failed for you, it works now — no action required.

For anyone driving the REST or WebSocket API directly: three response shapes
stopped declaring themselves closed to unknown fields. This only matters to
generated clients, which turned that declaration into a strict decoder and
would reject a whole response the next time a field was added. Nothing on the
wire changed, so nothing you receive today looks different.

The product name in the interface and documentation now reads OpenCCU
throughout. Cosmetic — no setting, topic or identifier moved.

# 0.71.0

Two fixes you may notice: an alarm entry countdown now reports the delay the
engine actually armed (it was reporting the zone default, ignoring a
per-sensor override), and a garage door no longer shows as permanently moving
in Home Assistant, Apple Home or Google Home when the drive reports an unknown
door state. No action required.

A note for anyone driving schedules through the REST or WebSocket API rather
than the web UI: a climate end time with an hour of 24 ("24:30") used to be
refused. It is now stored as 23:55 — which is what the CCU's own editor does
with the same input — and the write reports the correction back, so a client
can show that what was stored differs from what was sent. "24:00" keeps its
meaning as the end-of-day marker. Nothing changes for the web UI, which cannot
enter such a time.

# 0.70.0

A channel now carries its device-trigger event groups inline, so clients
build their event entities from one call instead of a round trip per
channel. No operator action; nothing existing changes.

# 0.69.0

**Breaking — the button-press entity is re-created.** A channel's keypress
`event` entity is re-keyed onto the daemon's event-group identity, so Home
Assistant removes the old entity and adds a new one. Its history, its area
and any customisation are lost, and automations or dashboard cards that
refer to it by entity id must be pointed at the new entity.

Old: `event.<device>_<channel>_event` — new:
`event.<device>_<channel>_event_group_keypress`.

The daemon retracts the old discovery config on first start, so the old
entity disappears instead of lingering as permanently unavailable. To see
which entities are affected before upgrading, search your Home Assistant
entity list for `_event` under this integration.

Impulse and device-error events are published for the first time in this
release; those entities are new and nothing changes for them.

- Fixes the identifier the daemon reports for device event groups over the
  REST and WebSocket API so it matches what clients actually build. No entity
  changes; the MQTT path is untouched.

# 0.68.1

- The daemon's API document now describes what `GET /devices/{addr}/cdps/{name}`
  answers with, plus four further responses. A generated client covers those
  routes now instead of leaving a consumer to guess the shape. No behaviour
  change.

# 0.68.0

- **Your system-variable and program entities are renamed once by this
  update.** They were identified by their name, so renaming a variable in the
  CCU WebUI silently created a new entity and abandoned the old one — with its
  history and every automation using it. They are identified by the CCU's
  internal id now, so a rename no longer does that.
- Update the Home Assistant integration in the same step. It carries the
  migration that moves your existing entities across; without it they are
  abandoned rather than moved.

# 0.67.1

- No change to the daemon's behaviour, the add-on, or anything your broker or
  Home Assistant receives. This release records that a long-standing
  difference between the daemon and the Python library it is measured against
  has been resolved: both now build the routing key for CUxD devices the same
  way. The daemon's side of that was already correct and is untouched.
- If you integrate against the REST/WebSocket API with your own client, the
  two published integration pages now describe the resolved state — including
  what still applies when your client is pinned to an older version of that
  library.

# 0.67.0

- Every route in the daemon's API document now carries a machine-readable
  operation name, so tools that generate a client from it cover the whole
  surface. Purely additive.
- Device lists carry each device's firmware and reachability details
  directly, so a client's start-up is one request instead of one per device.
- The MQTT entity-description table is maintained in the repository now,
  with a content-level regression test. Discovery payloads are unchanged.

# 0.66.1

- Version alignment with OpenCCU-Loom 0.66.1. The proxy itself is unchanged;
  the release lets API consumers see which devices are still being onboarded.

# 0.66.0

- Version alignment with OpenCCU-Loom 0.66.0. The proxy itself is unchanged;
  the release turns new-device onboarding into a wizard — a device reaches
  Home Assistant, Matter and webhooks only once you have named it and
  finished.

# 0.65.4

- Version alignment with OpenCCU-Loom 0.65.4. The proxy itself is unchanged;
  the release stops the device inbox from listing every paired device as
  waiting for approval.

# 0.65.3

- Version alignment with OpenCCU-Loom 0.65.3. The proxy itself is unchanged;
  the release corrects the published API description of the device-created
  event.

# 0.65.2

- Version alignment with OpenCCU-Loom 0.65.2. The proxy itself is unchanged;
  the release stops a CCU reconnect from reporting every paired device as
  newly created, and lets clients read when their login expires so they can
  renew before being disconnected.

# 0.65.1

- Version alignment with OpenCCU-Loom 0.65.1. The proxy itself is unchanged;
  the release makes Matter accessories conform to the device types the
  specification defines for them — thermostats stop serving measurement
  clusters they are meant to consume, metering plugs move their electrical
  readings onto their own accessory, and battery levels move onto the device's
  own accessory instead of a nameless extra one.

# 0.65.0

- Version alignment with OpenCCU-Loom 0.65.0. The proxy itself is unchanged;
  the release makes the daemon's calculated sensors reachable over Matter,
  surfaces the Security & Safety domain and the mDNS advertiser on the health
  page, and adds four capability tokens for surfaces a client could not
  discover before.

# 0.64.2

- Version alignment with OpenCCU-Loom 0.64.2. The proxy itself is unchanged;
  the release fixes a backup restore that left the daemon serving the
  configuration it had just replaced, and an MQTT settings save that reported
  success without reaching the running bridge.

# 0.64.1

- Version alignment with OpenCCU-Loom 0.64.1. The proxy itself is unchanged;
  the release documents a live-event field the daemon had been sending
  without describing it, so external clients can consume it.

# 0.64.0

- Version alignment with OpenCCU-Loom 0.64.0. The proxy itself is unchanged; the
  release adds the backup storage location and a delete button to the Backups
  page, an MQTT sensor for the daemon's own connection, and a ventilation
  select for garage doors. It also stops the daemon from reconnecting an
  interface it is still bringing up — which announced the whole fleet going
  offline and back on every start — restores the start-up events a Matter
  controller reads after pairing, and fixes the classic BidCos thermostats:
  HM-CC-TC showing no temperature at all, and the RF wall thermostats showing
  no humidity.

# 0.63.0

- Version alignment with OpenCCU-Loom 0.63.0. The proxy itself is unchanged; the
  release carries the medium and low findings of the full-codebase audit —
  saving channel configuration, configuration entities keeping their value,
  colour reaching Matter controllers, the raw-topic switch taking effect, and a
  number of device commands that sent values real hardware rejects.

# 0.62.0

- Version alignment with OpenCCU-Loom 0.62.0. The proxy itself is unchanged; the
  release carries the critical and high findings of a full-codebase audit —
  availability reporting during a CCU outage, MQTT reconnect after a reload,
  runtime-adopted CCUs keeping their periodic jobs, session and token revocation,
  the alarm domain's outage and shutdown behaviour, and several CCU-side reads
  that only ever worked against the simulator.

# 0.61.4

- Version alignment with OpenCCU-Loom 0.61.4. The proxy itself is unchanged;
  the release re-lands the classic-RF thermostat weekly-profile fix and corrects
  the install-mode sensor id so pairing-mode sensors seed on start.

# 0.61.3

- Version alignment with OpenCCU-Loom 0.61.3. The proxy itself is unchanged;
  the release is a full-codebase audit fix wave for the daemon — security
  hardening (Basic-auth rate limiting, logout closing open connections, a
  closed script-injection path), MQTT/Home-Assistant entity and backup fixes,
  alarm keypad-lockout fixes, and honest "unknown" status during a CCU outage.

# 0.61.2

- Version alignment with OpenCCU-Loom 0.61.2. The proxy itself is
  unchanged; the release corrects the 0.61.1 "Systemzustand" fix, which
  reached the wrong internal health tracker and reported a constant 0 % —
  the sensor now shows the CCU's real health score.

# 0.61.1

- Version alignment with OpenCCU-Loom 0.61.1. The proxy itself is
  unchanged; the release fixes three "Homematic(IP) Local for OpenCCU"
  integration bugs on the daemon side — an already-integrated OpenCCU being
  re-discovered on every Home Assistant restart, the per-interface
  connectivity sensors stuck on "disconnected", and the "Systemzustand"
  diagnostic sensor stuck on "unknown".

# 0.61.0

- Version alignment with OpenCCU-Loom 0.61.0. The proxy itself is
  unchanged; the release is the follow-up to the 0.60.0 audit — a fresh
  full-codebase pass and three defect waves headlined by security fixes
  (token revocation now severs live WebSocket sessions, the channel lock is
  enforced on every write path, HTTP Basic no longer bypasses CSRF), data
  integrity (a redacted config export no longer wipes stored secrets on
  import; backup restore clears the stale write-ahead log), and Home Assistant
  discovery no longer creating permanently-unavailable entities. The MQTT
  transport moves to go-mqtt v1.3.0. API clients: the north-bound contract
  version moves to 6.0.0 to match what the daemon already did.

# 0.60.0

- Version alignment with OpenCCU-Loom 0.60.0. The proxy itself is
  unchanged; the release is a maintenance release built from a full audit
  of the code base, fixing device-configuration writes, the interface
  connectivity display, a silent refused-arming path and several
  credential-handling defects in the daemon.

# 0.59.1

- Version alignment with OpenCCU-Loom 0.59.1. The proxy itself is
  unchanged; the release is a maintenance release fixing 136 defects
  across the daemon, including an alarm-engine lock-up and a crash.

# 0.59.0

- Version alignment with OpenCCU-Loom 0.59.0. The proxy itself is
  unchanged; the release adds Matter session diagnostics to the API.

# 0.58.6

- Version alignment with OpenCCU-Loom 0.58.6. The proxy itself is
  unchanged; the release gives the RF tunable-white dimmers a colour
  temperature, which they never had.

# 0.58.5

- Version alignment with OpenCCU-Loom 0.58.5. The proxy itself is
  unchanged; the release makes a siren silenceable again and restores
  several device values that were missing from every device.

# 0.58.4

- Version alignment with OpenCCU-Loom 0.58.4. The proxy itself is
  unchanged; the release stops a parameter from reaching Home Assistant
  under two different names, and shows enum values in your language over
  MQTT.

# 0.58.3

- Version alignment with OpenCCU-Loom 0.58.3. The proxy itself is
  unchanged; the release fixes device week profiles — Sunday, entries
  past the 24th, condition names, and durations that shortened on save.

# 0.58.2

- Version alignment with OpenCCU-Loom 0.58.2. The proxy itself is
  unchanged; the release fixes the hidden-parameters screen's
  week-profile categorisation and makes its rule badges concrete.

# 0.58.1

- Version alignment with OpenCCU-Loom 0.58.1. The proxy itself is
  unchanged; the release repairs the motion-detector reset added in
  0.58.0, which never reached the devices, and extends it to presence
  detectors.

# 0.58.0

- Version alignment with OpenCCU-Loom 0.58.0. The proxy itself is
  unchanged; the release adds the motion-detector reset to the daemon's
  alarm system, reachable through the surfaces this add-on forwards.

# 0.57.2

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.57.1

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.57.0

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.56.0

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.55.3

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.55.2

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.55.1

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.55.0

- Version bump in lockstep with the main add-on. No change to the proxy
  itself. The remote instances it fronts may now hide views through
  their own **Settings → Navigation & views**; the proxy passes whatever
  they serve through untouched.

# 0.54.7

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.6

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.5

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.4

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.3

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.2

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.1

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.54.0

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.53.1

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.53.0

- Version bump in lockstep with the main add-on. No change to the proxy
  itself.

# 0.52.12

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.12 too.

# 0.52.11

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.11 too.

# 0.52.10

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.10 too.

# 0.52.9

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.9 too.

# 0.52.8

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.8 too.

# 0.52.7

Version ride-along. No changes to the proxy itself; the change ships in the
paired instance — update the instance to 0.52.7 too.

# 0.52.6

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.6 too.

# 0.52.5

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.5 too.

# 0.52.4

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.4 too.

# 0.52.3

Version ride-along. No changes to the proxy itself; the fix ships in the
paired instance — update the instance to 0.52.3 too.

# 0.52.2

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance — update the instance to 0.52.2 too.

# 0.52.1

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance — update the instance to 0.52.1 too.

# 0.52.0

Version ride-along. No changes to the proxy itself; the features ship in the
paired instance — update the instance to 0.52.0 too.

# 0.51.0

Version ride-along. No changes to the proxy itself; the feature ships in the
paired instance (WS verbs for the add-on self-updater) — update the instance
to 0.51.0 too.

# 0.50.1

Version ride-along. No changes to the proxy itself; the fix ships in the paired
instance (CCU add-on runtime detection for the self-update mechanism) — update
the instance to 0.50.1 too.

# 0.50.0

Version ride-along. No changes to the proxy itself; the feature ships in the
paired instance (CCU add-on self-update on OpenCCU/RaspberryMatic) — update
the instance to 0.50.0 too.

# 0.49.3

Version ride-along. No changes to the proxy itself; the feature ships in the
paired instance (areas — room groupings with filters across the UI) — update
the instance to 0.49.3 too.

# 0.49.2

Version ride-along. No changes to the proxy itself; the fixes ship in the paired
instance (alarm setup wizard selects sensors/outputs inline; sirens shareable
across alarm zones without save errors) — update the instance to 0.49.2 too.

# 0.49.0

Version ride-along. No changes to the proxy itself; the change ships in the
paired instance (sysvar/program markers now steer HA's enabled-by-default for
hub entities) — update the instance to 0.49.0 too.

# 0.48.9

Version ride-along. No changes to the proxy itself; the fix ships in the paired
instance (channel-level custom-DP unique_ids for the HA drop-in) — update the
instance to 0.48.9 too.

# 0.48.8

Version ride-along. No changes to the proxy itself; the fix ships in the paired
instance (group editor shows its members by name again) — update the instance to
0.48.8 too.

# 0.48.7

Version ride-along. No changes to the proxy itself; the fix ships in the paired
instance (heating groups no longer stick in the device inbox) — update the
instance to 0.48.7 too.

# 0.48.6

**Security.** Completes the redirect-rewriting hardening against open redirects
(CodeQL). 0.48.5 gated the final rewrite; this closes the remaining leading-slash
checks in the rewrite helpers so a `//host` / `/\host` target can never be
emitted. Update the paired instance to 0.48.6 too. No user-visible change.

# 0.48.5

**Security & maintenance.** The proxy's redirect rewriting is hardened against
open redirects (CodeQL), and dependencies are refreshed. Update the paired
instance to 0.48.5 too. No user-visible change.

# 0.48.4

**Really fixes the live-connection flicker through this proxy.** 0.48.3's
`X-Forwarded-Host` approach did not survive every proxy chain; the daemon now
accepts the token-authenticated live WebSocket this proxy forwards regardless of
the forwarded host. Update the paired instance to 0.48.4 too.

# 0.48.3

**Fixes the live-connection flicker behind this proxy.** The proxy now preserves
the browser-facing `X-Forwarded-Host` a trusted upstream (e.g. Traefik) set, so
the daemon's live WebSocket accepts the handshake through the chained proxy.
Update the paired instance to 0.48.3 too (it carries the matching WebSocket
heartbeat fix and the group-picker change).

# 0.48.2

Version ride-along. No changes to the proxy itself; the fix ships in the paired
instance (security bump of a bundled OpenAPI-validation library,
GHSA-r277-6w6q-xmqw) — update the instance to 0.48.2 too.

# 0.48.1

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance (live WebSocket reconnect behind a reverse proxy; redesigned
heating-group member picker) — update the instance to 0.48.1 too.

# 0.48.0

Version ride-along. No changes to the proxy itself; the features ship in the
paired instance (heating-group administration — create/edit/delete; central
links show their live active state) — update the instance to 0.48.0 too.

# 0.47.4

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance (room/function combobox with inline create, iPad diagram
channel picker) — update the instance to 0.47.4 too.

# 0.47.3

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance (program-summary umlauts, diagram picker UX, energy/links/signal
UI) — update the instance to 0.47.3 too.

# 0.47.2

Version ride-along. No changes to the proxy itself; the fixes ship in the
paired instance (heating-group listing, per-channel visibility/lock, auth
toggle restart hint) — update the instance to 0.47.2 too.

# 0.47.1

Version ride-along. No changes to the proxy itself; the paired instance's
SPA fix makes the brand logo render again when accessed through this
remote proxy (update the instance to 0.47.1 too).

# 0.47.0 (unreleased)

Version ride-along with the OpenCCU-Loom device-workflows wave; no
changes to this add-on.

# 0.46.0 (2026-07-22)

Version ride-along with the OpenCCU-Loom device-admin wave; no
changes to this add-on.

# 0.45.0 (2026-07-20)

Version ride-along with the OpenCCU-Loom REST naming extension; no
changes to this add-on.

# 0.44.3 (2026-07-20)

Version ride-along with the OpenCCU-Loom data-point naming fix; no
changes to this add-on.

# 0.44.2 (2026-07-19)

Fix: instance names may contain capital letters (e.g. `OttoLoom`),
and stray surrounding whitespace (a classic paste mistake) is trimmed
instead of rejected — both previously broke saving the configuration.

# 0.44.1 (2026-07-19)

Initial release of **OpenCCU-Loom Remote** — an ingress proxy that
brings the Config UI of one or more remote OpenCCU-Loom instances into
the Home Assistant sidebar (no local daemon required).

- Multiple instances behind one panel: overview page with live status
  tiles (health, version), each instance under its own path.
- Optional per-instance API token: HA admins land in the remote UI
  without a second login; without a token the remote login page is
  proxied through.
- `http://` and `https://` upstreams; `tls_insecure` flag per instance
  for self-signed certificates.


