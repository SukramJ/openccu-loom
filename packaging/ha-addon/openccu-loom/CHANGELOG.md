# Changelog — OpenCCU-Loom HA Add-on

## 0.131.0

- **A state the CCU has not reported yet is shown as unknown.** Until the first
  report, Home Assistant shows "unknown" for locks, sirens, lights, covers, garage
  doors and valves over MQTT. An automation that reacts to such a state may see
  "unknown" for a short time after a start.
- **The lock tile shows the right state** for BidCos and HmIP locks, and offers
  both commands while the state is not known.
- **Releases sign the device editor**, so that the Homematic(IP) Local integration
  can check where it comes from.
- Diagnostic reports hide more identifiers.

The full list is in the changelog of the project.

## 0.130.0

- **Open and close move the slats of a blind too.** Close kept them at their
  angle, so the blind stopped a few percent short of closed or did not react.
- **The sliders for device and link settings no longer produce values such as
  16.74065.** Temperatures move in steps of 0.5.
- **The settings of a direct link are grouped by keypress**, and the page is much
  shorter.
- **The device data is on OpenCCU 3.89.16**: about 90 more models with a name and
  a picture, and link profiles for many more pairs of devices.
- **A session from a Home Assistant backup is no longer valid after a restore.**
  Whoever logs in to Loom itself does so once more then.
- An import of a backup is refused while ten or more imported ones are stored.
- Names and texts with a character that a CCU cannot store, such as `€`, are
  refused instead of arriving there changed.
- New setting for an own reverse proxy in front of port 8119:
  `north.rest.auth.trusted_proxies` limits login attempts per client.
- After a logout and a login as another user, the page shows nothing of the user
  before.
- The add-on is built on Alpine 3.24.

The full list is in the changelog of the project.

## 0.129.0

This release tightens several defaults. Please update, and make a backup
before: an earlier version does not open the database afterwards.

**Check before the update**

- **Callbacks only from the configured CCUs.** If no values arrive after the
  update and the log shows `callback.peer.refused`, switch **Restrict callbacks
  to CCU IPs** off in the settings and restart the add-on.
- **OIDC lets in only users who have a role.** Set `role_mapping`, or
  `allow_without_role` for the behaviour before.
- **Everybody who logs in to Loom itself does so once more.** The Home Assistant
  sidebar is not affected.
- **Alarm: "Require code to disarm: Always" is meant literally.** A zone without a
  PIN can no longer be disarmed over MQTT, system variables or MCP. Wrong codes
  count per zone.

**New and changed**

- **The first setup is done in the Home Assistant sidebar**; port 8119 no longer
  offers it.
- **Every CCU calls back on a secret address.** Nothing to set.
- **HTTPS stays on when the certificate does not load**, with a temporary one. The
  sidebar works with HTTPS switched on as well.
- **Settings → Users shows who is signed in** and ends their sessions.
- **Blind actuators set to roller shutter have no slats any more** in Home
  Assistant, the Config UI and Matter.
- **CUxD blinds get their cover entity**, and Home Assistant no longer warns
  about `tilt_opened_value` and `tilt_closed_value`.
- **Matter: a smoke detector whose state is not known yet is shown as not
  reachable** instead of "no smoke".
- The add-on is built on Alpine 3.23.

The full list is in the changelog of the project.

## 0.128.0

- **Loom can search at eQ-3 for newer device firmware once a day** and warns
  when there is some. Switch it on with **Search at eQ-3 once a day** on the
  Firmware page. Off by default, because eQ-3 learns the firmware version of
  the CCU; nothing is downloaded by itself.
- **MQTT: entities are named after their channel, without the device name in
  it.** Several switches of one device, for example an HM-LC-Sw4-DR, no longer
  all show the device name. Entity ids stay, automations are not affected.

The full list is in the changelog of the project.

## 0.127.0

- **Manage device firmware files on the Firmware page.** See which files the
  CCU stores, read their changelog, upload a `.tgz` file from eQ-3 and delete
  files. Not offered on openccu-lite, which manages these files itself.
- **Fetch device firmware from eQ-3.** **Search at eQ-3** lists what is newer
  than the firmware of your devices; one click stores a file on the CCU. Loom
  contacts eQ-3 only when you use this.
- **The device editor in Home Assistant says why it cannot open a device**
  instead of `[object Object]`.
- **A new openccu-lite system no longer takes the host name as its serial.**
  Existing systems are not affected.

The full list is in the changelog of the project.

## 0.126.0

- **Matter: the bridge opens for pairing only when you ask it to.** Use
  **Matter → Pair**. Before, a bridge without a controller was open for up to
  48 hours after a start. Controllers already paired are not affected. The
  setting `north.matter.commissioning.window_while_unpaired` brings the old
  behaviour back; it replaces `window_on_demand`, which is ignored.
- **Thermostats and heating groups show heating as soon as it starts and ends**
  (heating groups, HmIP-BWTH). Before, the display followed only with the next
  room temperature.
- **Wall thermostats show the heating of linked actuators** (HmIP-WTH,
  HmIP-STHD with a floor heating actuator or radiator thermostats). An
  HmIP-BWTH also shows heating while a linked valve is open.
- **The "Debug log" recording** in the diagnostics really records at debug
  level.

The full list is in the changelog of the project.

## 0.125.2

- **HmIP-eTRV-2 I9F**: the thermostat takes the name of its device, also if the
  channel names on the CCU lack the "I9F". Before, model and address were
  repeated in the names of its entities. The same applies to other models with
  such a suffix, e.g. HmIP-eTRV-B-2 R4M.

The full list is in the changelog of the project.

## 0.125.1

- **New direct links can be created again with the suggested description.** It
  contained a dash the CCU cannot store, and the web interface reported the CCU
  as unreachable. A text with such a character is now named as the cause.
- **HM-ES-TX-WM**: the CCU's gas counter is in m³ and its IEC counter in kWh.
  The IEC value was too low by a factor of 1000.
- **Matter**: an iPhone that asks the bridge for a direct answer while pairing
  gets one.

The full list is in the changelog of the project.

## 0.125.0

- **MAX! thermostats on Homegear get their climate entity**
  (BC-RT-TRX-CyG, BC-RT-TRX-CyN, BC-TC-C-WM and their variants).
- **MQTT**: the `info` topic of a device carries the channel names, and its
  `paramset_keys` name only the paramsets a channel really has.

The full list is in the changelog of the project.

## 0.124.0

**Before the update**

- **Take a backup, and make sure you know an admin password that is stored
  in the database.** Users and API tokens in the config file are taken over
  into the database once and no longer work next to it. If you changed a
  password only in the file later, the one in the database counts. The log
  names every ignored entry.
- **Check automations that use your alarm panel or pair wired devices.** The
  points below name what changes for Home Assistant.

**Alarm**

- **A burglary during a smoke, water or panic alarm raises an alarm of its
  own.** Before, it was only written to the journal. The zone stays armed
  during a smoke alarm: disarm before you open a window.
- **A silent panic is silent.** It switches on no siren and no light, and by
  default the alarm panel does not show it. An automation that waits for
  `triggered` no longer runs for it; use the Security event entity or the
  webhook.
- **Changing the mode of an armed zone needs the code**, as disarming does.
  Home Assistant does not ask for one unless *Require code to arm* is on:
  the change is refused, so disarm first or switch that option on. A CCU
  system variable can change the mode only with *Allow disarm and mode
  change via variable*.
- **Sirens and Home Assistant**: turning a siren off turns it off, a
  pre-alarm sounds on the chirp outputs, and a zone with a code can be armed.
- A panic button works more than once, and a zone or a sensor whose stored
  configuration cannot be read shows as a fault.

**Devices**

- **New wired BidCos devices are found with a bus search.** Home Assistant
  gets the button *Search for new devices (BidCos-Wired)*; the install-mode
  button and sensor of that interface go away.
- **Locks and door openers without a device profile** no longer show and send
  the opposite, and more control tiles show the actual state.
- **HmIP-DRG-DALI**: the switches of the schedules show their state, and
  channels 33 to 48 can be switched. HM-CC-RT-DN and HM-TC-IT-WM-W-EU have a
  battery level.
- "Reload from CCU" adds missing devices.

**Security**

- **The audit log records logins, failed logins and every change that
  lasts**, wherever it came from.
- **A login inside a URL of the settings is no longer shown**, neither in the
  settings and the redacted export nor in the log.
- "Determine" in the device settings needs the operator role.
- Client pairing has tighter limits and refuses requests from web pages.

The full list is in the changelog of the project.

## 0.123.0

- **Take a backup before this update if you use the Matter bridge.** The
  update changes the Matter database. An earlier version does not open it
  afterwards and its bridge stays off; the way back is the backup.
- **A quick turn-off of an HmIP dimmer is no longer lost.** An
  HmIP-DRG-DALI can report the old level once more right after a command;
  the turn-off that followed was then dropped.
- **Start values with an HmIP-FALMOT-C12.** A channel without an actuator
  no longer keeps all devices of the interface from getting their values
  in the bulk read at start.
- **The HmIP-RCB1 battery level** is calculated for its single AAA cell.
- **Matter**: a pairing window takes the first pairing request at once,
  and a dimmer whose level is not known yet no longer jumps to the end of
  its range. The Matter pages use clearer words for pairing.

## 0.122.0

- **Issues from diagnostic reports go through the issue form.** "Open
  GitHub issue" on a CCU or a Matter report opens the bug-report form
  with the report filled in, so the repository no longer closes it as
  written outside the form; you tick the checklist and describe what you
  saw.
- **Report issues tell reports apart.** The title names the kind, the
  code, the system and interface (or the Matter role), the failed step,
  the date, the report id and the daemon version; CCU and Matter reports
  use one layout for title and text.
- **The public JSON report is saved with the issue.** The same click
  downloads `<id>.public.json`, which the issue asks you to attach.

## 0.121.0

- **Diagnostic reports for every CCU.** When a diagnosis opens, the
  daemon keeps a report of the moments that prove it: the connection
  steps, the calls, the log and what the CCU answered. The new Reports
  page lists them, makes one on demand and shares a version with every
  identifier replaced.
- **Why a write did not take effect.** A report of kind "command" shows
  every write to a device: where it came from (UI, MQTT, Matter, the
  alarm system, …), the CCU's answer, whether the device confirmed it and
  its flags (unreachable, configuration pending).
- **Matter reports carry the CCU's side.** A Matter command or
  composition report names the CCU device behind the endpoint and what
  happened to it. A bridge that fails to start keeps its startup report,
  and the Matter status page links to it.
- **New diagnoses**: a call that keeps failing although the connection is
  up, and a second client registered at the CCU under the same interface
  id.
- **Warnings and the incident journal follow the diagnoses.** Each open
  diagnosis is one warning; the journal records when a diagnosis opens
  and clears, with a link to its report.
- **Weekly programs keep a duration or ramp time of 31 units below 1 h.**

## 0.120.0

- **Why a CCU cannot be reached, and who has to act.** Every CCU keeps a
  list of open reachability diagnoses. Examples: a CCU still starting,
  refused credentials, a CCU that does not answer, a callback port that
  could not be opened, a CCU that cannot call back. Each diagnosis says who
  has to act on it and clears once its cause is gone. Apps and Home
  Assistant read it through the API.
- **The CCU liveness check also runs without MQTT.**

## 0.119.0

- **Matter diagnostic reports.** The Matter bridge keeps a report of every
  pairing attempt, of a controller that stopped reaching it, of its
  software updates and of every start, with a diagnosis and the steps to
  take. The Matter diagnostics page lists them, makes one on demand and
  downloads each; "Open issue" files a version with every identifier
  replaced.
- **A Features page.** It shows what the connected CCU offers, how each
  feature's data arrives and what would unlock a missing one, beside the
  other system variants.
- **The system update is offered on OpenCCU only.** A stock CCU or
  debmatic no longer shows a system update it cannot run; on the OpenCCU
  Home Assistant app the Supervisor installs updates.
- **Unknown Logic values on openccu-lite read as unknown.** A sun position
  the Logic add-on does not know shows as unknown instead of its last
  value.
- **Matter node events reach admin connections only**, as the Matter
  pages' own stream already did.

## 0.118.0

- **Closer change times for system variables changed while the add-on was
  down.** After a restart or reconnect, a system variable whose value
  changed in the meantime is stamped with the CCU's last write of it
  instead of the moment the add-on noticed it.

## 0.117.0

- **System variables show when they last changed.** Every system variable
  now carries the time its value last changed and the time it was last
  seen, in the web interface (a new "Changed" column), the API and the
  assistant tools. The times survive a restart of the add-on.

## 0.116.0

- **"Last seen" per device.** When a device was last heard from — any
  report, changed or not — is now a Home Assistant timestamp sensor in the
  diagnostic category (disabled by default), a retained `last_seen` item on
  the raw MQTT plane (at most once a minute per device by default) and part
  of the assistant tools. It survives a restart.
- **Values of one CCU report share one time.** All values the CCU sends
  together now carry the time the report arrived, on REST, the WebSocket and
  MQTT alike.
- **Large device lists from the CCU arrive again.** Answers to the CCU's
  radio services are no longer sent in chunks they drop, so a device list
  for more than a few devices no longer counts as a failed call.

## 0.115.0

- **Home Assistant backups keep the database consistent.** The add-on now
  hooks into the Supervisor's backup, so a backup taken while the add-on
  runs holds a consistent copy of the database; after a restore the add-on
  takes that copy on its next start.
- **Matter bridge on go-fabric 0.38.2**, with the web interface 0.23.0.
- Updated Homematic and MQTT libraries; the REST API gains an optional node
  state (additive).

## 0.114.0

- **Firmware updates show up right away in Home Assistant.** After a
  device's firmware changes (an update installed, a newer version offered,
  or the update state), the add-on tells connected clients immediately.
  The update entity of the Homematic(IP) Local integration on the loom
  backend no longer keeps the old version until a reload (needs a client
  release that reads the new event).
- **Matter bridge on go-fabric 0.37.0.** Bridged devices no longer report
  the bridge's own vendor and product ID; name, model, serial number and
  firmware version are reported as before, and paired controllers keep
  recognising every device.

## 0.113.0

- **Matter bridge on the newest Matter stack.** The bridge runs on
  go-fabric 0.36.0 and its web interface 0.20.0. The bridged devices
  look the same to Apple Home, Google Home and others. If the bridge
  cannot finish part of its start, such as one fabric's identity, it
  keeps running and logs a warning.

## 0.112.2

- **Faster bulk changes on openccu-lite.** A change of many devices or
  settings at once on an openccu-lite box (2.2.0-rc.1 or newer) is applied
  directly instead of re-reading all of the box's metadata.

## 0.112.1

- **System-variable and program options on openccu-lite.** For an
  openccu-lite central with the Logic add-on, the central dialog now offers
  the options for system variables and programs (scan, markers, internal
  entries) instead of hiding them.

## 0.112.0

- **The connection to the CCU runs on a new foundation.** Registration,
  keep-alive and recovery after a lost connection now come from the shared
  go-hmrpc library. A lost registration (a failed ping, missed replies, or
  no callback for three minutes) starts the recovery, and every interface,
  CUxD included, is registered again. Devices deleted while the connection
  was down disappear after the reconnect.
- **Systems moved to new hardware keep their entities.** System variables,
  programs and the other hub entities keep their ids when the CCU is
  replaced or restored onto new hardware.
- **System variables and programs on openccu-lite**, served by the Logic
  add-on. While Logic is installed but not running, the UI says so.
- **System variables and programs linked to a device** appear on that
  device's card with `discovery_bundles: true`, as they do without it.
- **System variable values by push** (expert option, default off) on CCU
  firmware that supports it: changes arrive within about a second instead
  of at the next refresh.
- **Fixes:** a broker password containing `@` was partly written to the
  log; a text entity can be cleared from Home Assistant again; a CCU
  reached over IPv6 gets a callback address it can call; two centrals
  whose names differ only in case are refused instead of merging their
  devices; a broker URL with credentials in it is refused when the MQTT
  settings are saved.
- **For integrations:** the REST API is now version 20. A recovery in
  progress reports new stage names; older clients keep working and log a
  version notice until they are updated.

## 0.111.0

- **Direct links can be edited and added inside Home Assistant.** The
  device editor in Home Assistant's Homematic panel now brings the link
  profile page and the new-link wizard along, so opening a link's profile
  or adding a link from the device's links tab no longer sends you to the
  OpenCCU-Loom UI. The panel follows with the next Homematic(IP) Local
  release.
- **Shutters and blinds follow their position again.** HmIP shutter and
  blind actuators that report their state on the group channel (HmIP-BROLL,
  HmIP-FROLL, HmIP-BBL, HmIP-FBL, HmIP-DRBLI4, HmIPW-DRBL4) kept showing the
  previous position after a move; every cover of the device now follows
  the reported position.

## 0.110.0

- **No events are missed after the daemon restarts.** A client that
  reconnected after a restart could be handed events of the new run as if
  nothing had happened in between and skip its reload; every connection
  now names the daemon's run, and a client from an earlier run reloads.
  The Config UI does this already; the Home Assistant integration follows
  with its next client update.
- **RF dimmers with virtual channels** (HM-LC-Dim1PWM-CV and the other
  models of that kind) show each channel's own level, and a turn-on on a
  second channel is no longer dropped while the first one is on.
- **Matter:** the bridge runs on go-fabric 0.30. The thermostat week
  programs (`north.matter.thermostat_schedules`) no longer need a surface
  extension, so the node page lists none for them.

## 0.109.1

- **The device editor inside Home Assistant's Homematic panel follows
  Home Assistant's theme and dark mode.** It showed light fields and cards
  on the dark panel before.

## 0.109.0

- **Every device route can be bound to one CCU** with `?central=<name>`,
  so a device whose address repeats on a second CCU is reached there; the
  MCP device tools bind to the CCU they name the same way.
- **The change log records the CCU a change was made on and who an
  integration acted for**, and operators can read one device's change
  history.
- **A command whose reply the connection dropped is no longer sent
  again.** Only reads are repeated after a lost reply, so a button press, a
  firmware install or a paramset write reaches the CCU once.
- **Matter:** the bridge runs on go-fabric 0.28: a topology whose rebuild
  failed is rebuilt by the next sync, and one device the bridge cannot
  build no longer marks the whole selection "not in effect". Matter is
  back in the menu behind the Home Assistant remote add-on.
- **Breaking for API users (REST API 19.1.0):** the editor component's
  route list names the method; see the OpenCCU-Loom changelog.
- **Fixed:** `POST /diagnostics/rpc-recording` records again, and a
  deleted device's Matter endpoint numbers are freed after a store error.

## 0.108.0

- **The Matter bridge's credentials are encrypted in the database** under
  the master key the daemon already uses for configuration secrets, so a
  copied database or backup no longer gives them away. The first start
  seals the existing store; pairings are kept. Without that key, or with
  another one, the bridge stays off and the `matter.bridge` health entry
  says why; key rotation and the recovery command are described in the
  OpenCCU-Loom changelog.
- **The Matter bridge can be erased from the maintenance page** without a
  restart: paired controllers, credentials and endpoint numbers go, a
  fresh unpaired bridge comes up at once. The device selection and the
  node label are kept.
- **New setting `north.matter.commissioning.window_on_demand`**: the bridge
  opens no pairing window by itself and is discoverable only after a
  window is opened on the pairing page.
- **Controllers show each bridged device's model and firmware**, updated
  live after a firmware update, and the bridge reports why it started.
- **The node label takes effect without a restart**; it is limited to 32
  bytes. The Matter pages name the devices the bridge could not build and
  answer only under a known host name.
- **Breaking for API users (REST API 18.0.0):** the Matter node routes
  changed; see the OpenCCU-Loom changelog.
- **One daemon per data directory:** a second daemon on the same directory
  no longer starts.
- **Fixed:** a cover command is no longer dropped when only the group
  channel shows the target, and a blind command for one axis keeps the
  other axis at the own channel's value. A selected battery level no
  longer appears in Matter as a device of its own.

## 0.107.1

- **A sound with a repeat count the MP3 player cannot take is refused**
  instead of played with the previous count. The device takes at most 14
  repetitions; Home Assistant's `play_sound` offered up to 18.

## 0.107.0

- **Lights fade over a transition on every light whose device can fade**,
  over MQTT and the API as well, not only over Matter; the Home Assistant
  integration follows with its next client update. A light that cannot
  fade now tells Home Assistant so in its MQTT discovery.
- **Short ramp and on-times reach the device as set.** Half a second
  no longer arrives as zero, and 1.5 s no longer as 1 s; long durations
  are rounded instead of cut off.
- **A signal light switched on with a transition stays on** instead of
  staying dark.
- **Breaking for API users:** the MP3P status LED and sound player take
  their fade as `transition` (and the LED its on-time as `seconds`), like
  every other light; the old names `ramp_time` and `on_time` are no longer
  read there.
- **Removing an interface from a CCU frees its Matter numbers**, e.g.
  CUxD after moving to openccu-lite.
- **The update check explains GitHub's request limit** with the time it
  clears, instead of showing "unexpected status 403".

## 0.106.2

- **The CCU no longer logs a failed virtual-device update each time the
  add-on connects.** The CCU's confirmation call for virtual devices is
  now answered instead of refused.
- **An interface a CCU no longer has stops showing an error warning.**
  After an interface is removed from a CCU's settings, its old incidents
  no longer keep an error on the warning list; they stay in the incident
  history.

## 0.106.1

- **HmIP devices keep reporting their state on OpenCCU 3.89.14.** Since
  that CCU update, switching worked but the new state never came back and
  the connection to HmIP was re-established every three minutes.
- **A finished background firmware download no longer cuts off HmIP.**
  Devices that are ready for a firmware update now show it right away.
- **A lost connection to a CCU interface is noticed within about a
  minute** instead of three minutes, and re-established at once.
- **Uploading a backup for restore reaches the CCU again,** and a refused
  upload is reported instead of shown as done.
- **A column filter in a table that matches nothing can be cleared
  again,** e.g. a model filter in the device list.
- **A heating week profile with a long comfort phase no longer shows the
  night hours highlighted.**

## 0.106.0

- **Signal lights offer their effects.** HmIP-BSL, HmIP-WRC6-230 and the
  other fixed-colour signal lights list their blinking, flashing and
  billowing modes as effects and take them; a switch-on carries colour
  and effect in one command and keeps the colour that is set.
- **A signal light switches on again on a plain switch-on.** It used to
  stay dark when switched on without a brightness.
- **The HBW-LC-RGBWW-IN6-DR colour dimmers have their colour again.**
- **A second daemon serving the same CCU is no longer mistaken for this
  one.** Every installation announces its own id; a daemon listening on
  localhost only no longer announces itself on the network.
- **The device editor is available as a web component** for the Home
  Assistant integration's panel.
- **Selecting a week program on a heating group no longer breaks its
  settings page in the CCU WebUI.**

## 0.105.0

- **Home Assistant entities survive a restart of a central.** A restart
  of a central or a cache reset no longer deletes and re-creates the
  MQTT entities in Home Assistant: renamed entity ids and helpers built
  on an entity (switch as x) are kept. Only what is really gone is
  removed once the devices are loaded again.
- **Dropping an interface removes its devices completely.** Their hidden
  and locked channels, recording exceptions and Matter exposures go with
  them.
- **Changing only the API token file of a central restarts it.**

## 0.104.1

- **Editing a running central takes effect on save.** Changing the
  host, the ports, TLS, the credentials, the system type or the
  interfaces of a central restarts that central on the new
  configuration; a restart of the add-on is no longer needed. Its
  hidden and locked channels, visibility and recording exceptions,
  Matter exposures and open security faults are kept; a fault that
  still stands keeps its age and acknowledgement and is not reported
  a second time.

## 0.104.0

- **Version follows OpenCCU-Loom 0.104.0**, in which the CCU add-on on
  an openccu-lite box switches the central a move from OpenCCU brought
  along to openccu-lite by itself. Nothing changes for the Home
  Assistant add-on.

## 0.103.0

- **Breaking — MQTT sub-devices are Home Assistant child devices and
  need Home Assistant 2026.11.** With `north.mqtt.sub_devices_enabled`
  on, channel groups and the schedule are published as child devices
  of their device. Restart Home Assistant or reload its MQTT
  integration once after the upgrade; an older Home Assistant drops
  these entities. Entity ids and topics are unchanged. Details are in
  the OpenCCU-Loom changelog.
- **A CCU central can be switched to openccu-lite, and back.** Saving
  the central with an API token or an approved pairing failed after a
  box moved from OpenCCU to openccu-lite.
- With `north.mqtt.discovery_bundles`, a device document describes the
  device whichever entity is published first.

## 0.102.1

- **Version follows OpenCCU-Loom 0.102.1**, which fixes the start of
  the CCU add-on on an openccu-lite box. Nothing changes for the Home
  Assistant add-on.

## 0.102.0

- **The Projection tab is now one matrix**: a row per channel entity and
  parameter, a column per plane (Matter, Home Assistant, MQTT, REST,
  measurements). It opens on what appears somewhere; open a row for the
  name it has there or for the rule that leaves it out.
- **Fixed: a CCU or box added with "detect automatically" could stay at
  "waiting" until the add-on was restarted.**
- **Incidents name their type and interface**, which Home Assistant's
  incident list on this backend reads. REST API 16.4.0.
- **Matter stack go-fabric 0.22.2**: the bridge keeps announcing itself
  when no network interface was up at start, and a failed first pairing
  no longer reopens the pairing window.

## 0.101.0

- **A Projection tab in the device detail** shows how the device appears
  on Matter, in Home Assistant (MQTT discovery), on the raw MQTT topics,
  on REST and in measurement forwarding: what is published and under
  which name, and for everything left out the rule behind it. Useful
  when a device or an entity is missing where you expect it.
- **For assistants and scripts**: the same answer through the MCP tool
  `get_device_projection` and `GET /devices/{addr}/projection`.
- **REST API 16.3.4**, additive since 16.2.0.

## 0.100.0

- **Breaking: the daemon no longer stores measurements or draws charts.**
  The Diagrams and Energy views and the chart on the device detail are
  gone, and the embedded history with them. Measurements are forwarded to
  InfluxDB v2 instead (Settings, Measurements); draw charts there or in
  Home Assistant. Recorded measurements are not migrated; the old
  `history.db` is left in place and can be deleted.
- **Breaking: a `config.yaml` that still sets `persistence.history` is
  refused at start.** Move the export settings to `north.measurements`;
  settings saved through the Config UI are taken over automatically.
- **The Overview and Favorites views are gone.** The Config UI is the
  console of the bridge; operate devices from Home Assistant or another
  client. The device list and device detail keep their values and
  controls.
- **The device editor is visible again when the UI is opened through Home
  Assistant** with `north.ui.embedded` on and one CCU.
- **A navigation profile for openccu-lite**: opened through the interface
  of an openccu-lite system, the Config UI hides what that system provides
  itself (users, sign-in, device firmware).
- **openccu-lite systems are followed as they are today.** A restore onto
  an openccu-lite system works again, sign-in through its interface
  follows the account's level there (a read-only account is a viewer),
  devices load faster, and a start no longer asks sleeping or unreachable
  BidCos-RF devices for their values. Run as the add-on on such a system,
  the daemon's warnings appear on its Status page.
- **REST API 16.2.0.** Clients built against API 15 need an update.

## 0.99.0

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

## 0.98.0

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

## 0.97.3

- **No surplus entities after an add-on restart.** While the add-on was
  starting, a Homematic(IP) Local that was already running could read devices
  whose visibility rules were not yet applied and create entities for
  maintenance parameters, duplicate channel switches and the like; after the
  next Home Assistant restart those stayed behind as unavailable orphans.
  Devices are now handed out only once they are complete. Remove the orphans
  once (Settings → Devices & services → Entities, filter "unavailable"); they
  do not come back. The matching client fix is tracked in
  openccu-loom-client#236.

## 0.97.2

- **Service messages show the CCU's text.** A sabotage of a classic Homematic
  window contact read `ERROR-7` in Home Assistant and over MQTT; it reads
  "Sabotage" now, like in the CCU. Acknowledging or suppressing such a message
  works as before.
- **API clients:** REST API 15.7.0. `ServiceMessage` gains the optional
  `value` and `value_text`; the MQTT service-messages rows gain
  `display_name`, `value` and `value_text`. Nothing else changes.

## 0.97.1

- **Glass wall thermostats: the heating schedule has its own id.** Since
  0.97.0 the heating schedule and the switch schedule of an HmIP-WGT or
  HmIP-WGTC had the same id, so Home Assistant could show only one of them.
  The heating schedule now has its own id; every other schedule keeps its id.
- **API clients:** REST API 15.6.0. The `unique_id` of the heating schedule of
  these devices changes; nothing else does.

## 0.97.0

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

## 0.96.0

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

## 0.95.0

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

## 0.94.0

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

## 0.93.0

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

## 0.92.2

- **Matter library update (go-fabric v0.7.3).** More robust connections
  to Matter controllers: no lost messages when a TCP connection drops,
  no evicted controller sessions, stable event numbering after a
  restart and a stable network name. Nothing needs to be re-paired.

## 0.92.1

- **"Last refreshed" shows each device's last report again.** The
  periodic value check no longer stamps every device with the same time.
- The CCU WebUI's temporary copy of a program you edit no longer shows
  up as a program of its own.
- Built with Go 1.27.3, which no longer trusts known-compromised
  intermediate certificates on TLS connections (e.g. to an MQTT broker).
- **Matter library update (go-fabric v0.7.0).** A flood of forged
  packets can no longer exhaust the bridge, shutdown waits for running
  requests, and after the last controller is removed the bridge reopens
  pairing on its own. Nothing needs to be re-paired.

## 0.92.0

- **Matter bridge on go-fabric v0.5.4.** More of the bridge now runs in
  the Matter library. Pairings, device numbers and the names you gave
  devices in Apple Home or Google Home carry over; nothing needs to be
  re-paired.
- **Broken vendor certificates no longer pair as a test device.** If you
  configured your own attestation files and they do not load, the bridge
  keeps serving every paired controller but refuses new pairings, and
  Diagnostics shows why. Without own attestation files nothing changes.
- The smoke detector reports alarm and all-clear events to Matter
  controllers.
- Dimmers and the MP3 player follow the Matter reference on two rare
  level edge cases; holding a volume button cannot jump the player to
  full volume.

## 0.91.1

- **Colour for the fixed-colour lights in Apple Home and other Matter
  controllers.** HmIP-BSL, the HmIP-MP3P signal channels and HmIPW-WGC
  show a colour picker; a colour you pick snaps to the nearest of the
  device's eight colours and the app shows where it landed.
- Both channels of the 2-channel HB-LC-Bl1-Velux are covers now.
- **Licence:** the source code moves from MIT to the Apache License 2.0
  with this release (ADR 0085). Nothing changes for using the add-on.

## 0.91.0

- **Matter bridge rebuilt on go-fabric v0.4.0.** Every bridged device is
  served through the library's device layer and node facade. Pairings,
  fabrics and device identities carry over; no re-pairing is needed.
- **Behaviour changes on the Matter side:** an unpaired bridge opens its
  own commissioning window for 48 hours after every start (the configured
  passcode); the settings `concurrent_pairings` and `case.*` are accepted
  but have no effect any more; the Matter "reboot count" starts again at 0
  with this update.
- **Matter over TCP**, opt-in with `north.matter.tcp` (`incoming` lets a
  controller move large reads off the radio-friendly retry transport).
- **Matter subscriptions survive a restart**: controllers no longer show
  the bridge as unresponsive for a while after an add-on restart.
- **Groups and scenes** written by a Matter controller are real now and
  survive a restart.
- **"Last refreshed" per device** in the device list and on the device
  page: when the CCU last confirmed the device's values, even when nothing
  changed.
- **Home Assistant discovery:** one component HA refuses no longer costs
  the whole device, and the device-error event entity that HA never
  created now exists.

## 0.90.0

- **Security update:** built with Go 1.27.2, which fixes vulnerabilities in
  the HTTP, TLS and HTML-template code the add-on uses. Update soon.
- **Direct links look like the CCU's.** The list is headed *Sender | Link |
  Receiver*, can be grouped by sender or receiver, and offers *Edit* and
  *Delete* on every row.
- **New links in three steps**, as in the CCU: pick the first partner,
  then a matching second one, then name the link. *Create and edit* opens
  the new link right away.
- **Each link has its own settings page.** Pick a profile (for example
  *Switch on / off*) and only its settings are shown; *Expert* shows them
  all, short and long keypress side by side. One *Apply* writes both ends.
- **Device and channel parameters on one page** on a device's *Configure*
  tab: the device parameters, then a block per channel with its name,
  rooms, functions and settings, and one *Apply* for the whole device.
  Channels other than the first read their settings from the device only
  when you open them.
- **One expert mode.** The switch in the parameter editors and the one in
  Settings are now the same. The technical parameter names (`ON_TIME`, …)
  are shown only in expert mode.
- Export and import of a channel's settings moved into the "⋯" menu of the
  parameter editor.

## 0.89.0

- **MQTT topics and payloads changed.** Topics follow the
  mqtt-smarthome 2.0 layout (`<base>/status/…`, `<base>/set/…`,
  `<base>/meta/…`), state payloads are `{"val", "ts", "lc", "hm"}`, and
  `bridge/status` is now `connected` (0/1/2). Your Home Assistant
  entities are not affected: they keep their identities and follow the new
  topics on their own. Node-RED flows, dashboards, Telegraf or scripts that
  read the raw topics must be updated.
- On first start the add-on clears the old retained topics it left on the
  broker.
- A central named `alarm`, `security`, `system`, `bridge`, `ha` or like a
  topic function (`connected`, `status`, `set`, `info`, …) is refused at
  start. Rename it before updating.
- New MQTT maintenance topics, on by default: set the log level, restart
  the add-on and read periodic stats under `<base>/maintenance/…`. Anyone
  who may publish on your broker can use them; restrict
  `<base>/maintenance/#` with broker ACLs if needed.
- Matter bridge: updated to Matter 1.6.1. Smart plugs report a newer
  device-type revision; your controller normally picks it up by itself, and
  if a plug looks wrong, re-pairing the bridge fixes it.
- Matter "stop" on a garage door still stops the door in every situation,
  also right after it started moving.
- Inside the openccu-lite shell the Config UI follows the shell's theme and
  language. It used to stay dark whenever the computer was set to dark, even
  under a light shell, and ignored its own theme setting there. Nothing
  changes in Home Assistant.

## 0.88.0

- **New devices wait for you.** A device paired after this update is
  listed under "New devices" until you accept and release it; only then
  does it reach MQTT / Home Assistant, Matter and webhooks, under the
  name you gave it. Devices you already have are not affected. To get the
  old behaviour back, switch off "Hold new devices until released" in the
  central's behaviour settings.
- The add-device dialog takes the name, rooms and functions and accepts
  and releases in one step.
- "Inbox" is now "New devices" and is available on every system,
  including openccu-lite.
- With Home Assistant on the openccu-loom backend, a waiting device
  appears as a repair issue that asks for its name. This needs the
  matching update of the Home Assistant integration.
- Removing a device that is already gone no longer shows a gateway
  error.
- On openccu-lite, a device paired right after start-up is no longer
  missed.

## 0.87.0

- Pairing a device now starts from the device list: a new "Add device"
  dialog starts the pairing window, lists devices as they join and lets
  you accept and name a waiting device right there. It also works with an
  openccu-lite system, where pairing could not be started from the Config
  UI before.
- With two systems that share an interface name, pairing now reaches the
  one you chose.
- For an openccu-lite system the Config UI no longer offers options for
  system variables and programs, which such a system does not have.
- A stock CCU and debmatic are no longer offered the system backup; only
  OpenCCU and openccu-lite can create one.
- Encrypted openccu-lite backups can be restored and imported.
- A restore your token is not allowed to run is shown disabled with the
  missing scope instead of disappearing.

## 0.86.1

No change you need to act on, and nothing behaves differently. The
release corrects the API description that client programs are generated
from (REST API 13.5.3).

## 0.86.0

No change you need to act on in the add-on. The daemon now tells clients
where it runs and which login paths it accepts, so the Home Assistant
integration can offer only the setup that fits (REST API 13.5.1). The
login page shows Single Sign-On only when it is configured. On an
openccu-lite system, heating groups can be created and edited.

If you run the daemon outside this add-on and relied on
`OPENCCU_LOOM_SUPERVISOR=1` to accept Home Assistant Ingress requests,
also set `OPENCCU_LOOM_DEPLOYMENT=ha-addon`. This add-on sets it itself.

## 0.85.0

No change you need to act on. The release moves the daemon's development
and test simulator to godevccu; on a CCU the add-on now also installs its
openccu-lite manifest. The REST API reports 13.4.0.

## 0.84.1

Fixed: pairing the Home Assistant integration (or any other program)
with the daemon failed with "CSRF check failed" — the request never
reached the tokens panel. Pairing works now; nothing to configure.

## 0.84.0

Changed: the CCU serial is visible to operators, not only to admins, so
a client paired with operator rights — such as the Home Assistant
integration — can finish its setup. The network coordinates (host,
ports, WebUI address) stay admin-only.

Under the hood: built with Go 1.27.1, with the shared MQTT and Home
Assistant discovery libraries at their Go 1.27 releases. No MQTT topic
or discovery payload changes, nothing to do on upgrade.

Also new, for OpenCCU-Loom installed on an openccu-lite box (this HA
add-on is unaffected): programs can reach the daemon through the box
with a box API token paired at the box, instead of a stored box password.

## 0.83.0

New: **device administration.** Configuration writes are checked
against the channel's own parameter description before they reach the
CCU, and after every write the daemon re-reads the stored
configuration and reports what was actually applied — the interface
processes accept writes they then drop, clamp, or persist unusably.
One channel's settings can be copied to identical channels in one
step, and a repair action rebuilds a device's stored configuration
when it has gone bad. BidCos-RF users get a reception (RSSI) matrix, a
per-device receiver proposal, and direct RF-gateway assignment.

Fixed: after a firmware update or re-pairing the daemon could deliver
mistyped values for the affected device until a restart; a recovered
CCU connection now re-reads device values immediately instead of
waiting for the next event or the periodic sweep. "Restore config" is
no longer offered on HmIP devices — only the BidCos-RF daemon
implements it.

Also new, for OpenCCU-Loom installed on an openccu-lite box (this HA
add-on is unaffected): the Config UI can be served through the box's
own web server, and the box login signs the operator into the daemon's
UI — no second login.

## 0.82.0

New: **every device shows its picture.** The device artwork ships inside
the add-on now, so the device detail page shows the product picture —
also for an openccu-lite system, which has no CCU web UI to fetch it
from. A model newer than the shipped set still comes from your CCU.

New for OpenCCU-Loom **installed on an openccu-lite system** (this HA
add-on is unaffected, but a co-installed box profits): the box hands the
add-on its own API token, so a first start with no systems configured
sets the local box up by itself — nothing to pair, nothing to paste.
Backups and reboots still ask for a paired token. The ports the add-on
listens on now appear as labelled switches on the box's Addons page
instead of needing a manual firewall rule, and the Settings button
opens the Config UI in a new tab instead of ending in the box's
"refuses to be embedded" notice.

Also new: an API token for an openccu-lite system can be read from a
file (`api_token_file`) — it is re-read on every request, so a rotated
token or a remounted container secret takes effect without a restart.

Also fixed: after a CCU connection is re-established, ping-pong
diagnostics start clean — pings the lost connection left unanswered no
longer show up as mismatch warnings against the new one.

## 0.81.0

New: **pair a client instead of pasting a token.** A program on your
network (the Home Assistant backend above all) can ask this add-on for
its own API token: it shows a six-digit code, the request appears at the
top of Settings → API tokens, and you approve by typing that code.
A wrong code rejects the request; nothing is ever granted without your
typed approval, admin tokens stay manual-only, and the switch lives at
north.rest.auth.pairing.enabled. Waiting requests also show up as a
warning on the Diagnostics page.

Also fixed: a central's address is now validated wherever you enter it
(add/edit over the web UI included, IPv6 in brackets now accepted), not
only in the config file.

## 0.80.1

Fixes for OpenCCU-Loom running as an add-on directly on an openccu-lite
system; nothing changes for this Home Assistant add-on.

## 0.80.0

New: a **Licenses** page lists every component the add-on ships and its
license, and **warnings** collect what needs attention — unhealthy
components, recent errors, service-message backlogs — in one place. Each
user can mute a warning for 1, 7 or 90 days; it comes back early if its
cause returns after clearing.

In Home Assistant, the service-message count now keeps long-term
statistics, and the connection latency is shown as a duration. Entity ids
do not change.

For openccu-lite systems running OpenCCU-Loom as a CCU add-on on the box
itself: a restart from the web UI no longer leaves it stopped.

## 0.79.0

New: the add-on can now connect to **openccu-lite** systems as well as to
CCUs, and both can run side by side. Add one in Settings → CCUs (or in the
first-run wizard) with "Identify system": the add-on recognises the box,
shows its certificate fingerprint for you to compare, and pairs with it —
you enter a six-digit code on the box, and the access token never leaves the
add-on. A token created on the box can be pasted instead.

What a system cannot do is hidden, with the reason, instead of offered and
failing: a box has no system variables, programs or inbox, so those views
disappear on a fleet of boxes, and an action the box's token does not allow
names the missing permission. Rooms and functions that nest on a box are
edited as trees, and two rooms of one name stay apart by their path
("Ground floor › Kitchen").

Heating groups on a box can be listed and deleted; creating and editing them
is not offered yet, because the box's own group save currently fails.

Nothing changes for a CCU. For integrations that call the REST API directly:
the API is now version 12.0.0 — creating a room or function answers its id
as a number (it always did; the documentation said text), and on a box
without numeric ids the answer names the new entry's path instead.

## 0.78.1

Documentation and tooling only — the daemon is unchanged. If you turned
`north.mqtt.discovery_bundles` on and wanted to go back, 0.78.0 left you with
no working way out: the rollback command in the manual could not be executed
at all (it used a wildcard in a publish topic and two mutually exclusive
flags, so `mosquitto_pub` rejected it before dialing), and
`script/clean-mqtt-discovery.sh` — the fallback — could not see device
bundles, because its topic filter had one level too many.

Both are fixed. The manual now tells you to list the retained topics the
broker actually holds (`mosquitto_sub --retained-only`) and clear those, and
the script clears device bundles as well as per-entity configs. The
`north.mqtt.discovery_bundles` option itself is documented for the first
time, including what turning it back off costs: one boot with the affected
devices missing, self-healing on the next restart.

## 0.78.0

Changed, and it affects you only if a name on your system carries an accent
that is not a German umlaut, or a double underscore. The daemon had two
different rules for turning a name into a Home Assistant identifier, and they
disagreed. There is one rule now, the shared one, and it fixes two real
defects:

- A CCU, system variable or program named "Café" produced the identifier
  "caf" — the same identifier as one named "Caf". Two objects, one entity,
  and nothing anywhere saying the second one existed. "Café" now becomes
  "cafe". The same applies to Spanish, Danish, Swedish, Norwegian and French
  accents.
- A name like "Watchdog:_CCU-Jack" produced a double underscore that nothing
  else in the daemon could produce. It is a single underscore now.

Your entities keep their history, their statistics, their entity ids and every
automation that names them — the entity identity does not move. What does move
is the discovery topic and the device identifier, so on first start after the
upgrade the affected device cards are re-created: re-apply the area and the
name on the CCU's device card and on any BidCoS-RF, HmIP-RCV-1, INT000* or
CUxD card, and re-point automations that target those devices rather than
their entities. The old entities are removed automatically; you do not have to
clear anything by hand.

German names are not affected. "CCU Küche" was "ccu_kueche" before and is
"ccu_kueche" now.

Changed, and it affects you only if you set **`topic_base`** to something
other than `openccu-loom`. If you never touched that setting, this one is a
no-op for you and nothing on your system moves.

The Home Assistant discovery topics did not use `topic_base`, although the
whole point of that setting is to give a daemon a namespace of its own. Two
OpenCCU-Loom daemons on one broker — even with different `topic_base` values,
even bridging different CCUs — wrote their discovery configs to the same
topics. They overwrote each other's, and worse, each one's automatic cleanup
pass deleted the other's entities on every start, silently. The alarm,
security and add-on-update entities collided this way between *any* two
daemons, because those carry no CCU name at all.

The discovery topic now carries your `topic_base` in front of the node id, so
two daemons cannot reach each other's entities.

Your device and CCU entities keep everything: history, statistics, entity ids,
device cards, areas, and every automation and dashboard card that names them.
Not even a device card is re-created.

Three groups of entities do change, and only if you set a custom `topic_base`:
your **alarm panels**, your **Security & Safety** entities and the **Add-on
Update** entity. Those had one fixed name shared by every daemon, so two
daemons declared the same identity to Home Assistant and it kept only whichever
one it saw first — the second daemon's alarm panels simply never appeared.
They now carry your `topic_base` too, which means Home Assistant sees them as
new entities: they lose their history and their entity ids, and any automation
that arms a panel or reads a security entity has to be pointed at the new one.
The old rows stay behind as unavailable "restored" entities until you delete
them (Settings → Devices & services → Entities, filter *Restored*).

The old discovery topics are **not** cleared automatically any more, and this
is the important caution. A leftover topic looks exactly like the topic a
second daemon on the default `topic_base` is using right now — there is no way
to tell them apart — so clearing them by default meant deleting that daemon's
entities and device cards, with nothing to restore them from. If no daemon on
the default `topic_base` shares your broker, set
`north.mqtt.discovery_retract_unscoped: true`, start the add-on once, and set
it back to `false`; the leftovers are cleared on that start. Otherwise leave it
off and clear them by hand — the migration guide
(`docs/external-clients/ha-unique-id-migration.md`) has the commands.

## 0.77.0

Changed: the Config UI looks and behaves the same on every page. Views used to
each bring their own page width, title styling and tab strip, so the content
shifted as you moved between them — that is gone. The same applies to the
filter dropdowns above lists: they are one control now, the same height as the
buttons beside them, and they carry a proper name for screen readers instead of
a hover tooltip.

Changed: more lists are sortable, filterable tables. Links and schedules were
card lists — on a real CCU they run into the hundreds, and nothing lined up
down the page. The alarm journal, the walk-test checklist and the Matter
session and exposure lists were tables that could not sort and, on a phone,
scrolled sideways instead of folding into cards. All of them now behave like
the device list: click a column to sort, filter a column whose values are a
fixed set, and read them on a phone. The Matter exposure list keeps its
grouping by device while gaining the sort.

Changed: the tab strips above the message list and in a channel's keypress
sections match the rest of the UI — they were a little shorter than every other
strip, and the keypress one was hard to read in dark mode.

Changed: a sort you pick is remembered. Nine tables forgot it as soon as you
left the view.

## 0.76.0

Changed: the device pages are tables now. The device list drops the card grid
for a single sortable table — each column has its own filter, and expanding a
row shows that device's channels, from where you can jump straight into a
channel's editor. If you used the card view, it is gone; the layout toggle went
with it. On a device, the channel strip became a table too, with the channel
number, the direct-link role (sender, receiver or both), the data-point count
and a link count, and the selected channel's editor follows underneath.

Added: configuration writes are shown before they are sent. Saving a MASTER or
LINK paramset opens a summary of every value it will change — from and to, in
the units the form shows — together with the exact request. It is on by
default and can be switched off under Settings; ordinary control actions
(switching a light, setting a temperature) are never delayed by it. Afterwards
the device is read back and any value it did not keep is flagged on the row,
because the CCU's two backends disagree here: one silently clamps an
out-of-range value, the other stores it rejected. Until now a plain "Saved"
could follow either.

Added: the parameter editor lists parameters as rows instead of cards, each
showing its permitted range and default next to the field, so a value is
refused before you send it rather than after.

Fixed: accepting a paired device with "rename channels too" renamed only the
device. Fixed: saving a direct link could report a failure the CCU had actually
accepted. Fixed: HmIP door-lock operation modes are named instead of showing
raw tokens, and an enum label no longer changes between restarts or borrows
another parameter's wording.

Fixed: a daemon whose callback listener could not start — a port already in
use, or a second daemon on the same host — reported itself healthy while no
CCU event could ever reach it. That now shows as "degraded" on the health
page, naming the listener that is down.

## 0.75.0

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

## 0.74.0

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

## 0.73.0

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

## 0.72.2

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

## 0.72.1

Nothing you will notice, and that is the honest summary.

A CUxD value sent over BIN-RPC could differ from what the CCU firmware itself
writes, by about a ten-billionth of a unit on negative numbers. Too small to
change what any device does; corrected anyway, because there was no reason to
differ from the firmware. Four further rules about lock and window devices were
re-checked against the CCU's own sources and came back confirmed — the rules
were already right, only their justification pointed at the wrong place.

Also fixed: two internal release checks that had never actually run. No effect
on a running installation.

## 0.72.0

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
wire changed, so nothing you receive today looks different. The openccu-loom
Python client picks the tolerance up with its next release; until then it
behaves exactly as before.

The product name in the interface and documentation now reads OpenCCU
throughout. Cosmetic — no setting, topic or identifier moved.

## 0.71.0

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

## 0.70.0

A channel now carries its device-trigger event groups inline, so clients
build their event entities from one call instead of a round trip per
channel. No operator action; nothing existing changes.

## 0.69.0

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

- Fixes the identifier the daemon reports for a device's button / impulse /
  error event groups over the REST and WebSocket API. It did not match what
  the Python client and the reference stack build, so the value could not be
  used by anything that received it. Nothing to do on your side: no entity
  changes, and the MQTT path is untouched.

## 0.68.1

- The daemon's API document now describes what `GET /devices/{addr}/cdps/{name}`
  answers with. It never did, so a tool that generates a client from the
  document produced no type for that route and a consumer had to write the
  shape by hand — one guessed wrong, and custom-data-point entities failed to
  appear until it was corrected. Four further responses gained a description
  in the same pass. Nothing about the daemon's behaviour changes.

## 0.68.0

- **Your system-variable and program entities are renamed once by this
  update.** They were identified by their name, so renaming a variable in the
  CCU WebUI silently created a new entity and abandoned the old one — with its
  history and every automation using it. They are identified by the CCU's
  internal id now, so a rename no longer does that.
- Update the Home Assistant integration in the same step. It carries the
  migration that moves your existing entities across; without it they are
  abandoned rather than moved.

## 0.67.1

- No change to the daemon's behaviour, the add-on, or anything your broker or
  Home Assistant receives. This release records that a long-standing
  difference between the daemon and the Python library it is measured against
  has been resolved: both now build the routing key for CUxD devices the same
  way. The daemon's side of that was already correct and is untouched.
- If you integrate against the REST/WebSocket API with your own client, the
  two published integration pages now describe the resolved state — including
  what still applies when your client is pinned to an older version of that
  library.

## 0.67.0

- Every route in the daemon's API document now carries a machine-readable
  operation name, so tools that generate a client from it cover the whole
  surface instead of most of it. Purely additive — nothing on the wire
  changed.
- Device lists now carry each device's firmware and reachability details
  directly. A client that reads them no longer has to ask the daemon once
  per device, which makes its start-up a single request instead of one per
  device on a large installation.
- The Home Assistant entity-description table behind MQTT discovery is now
  maintained in the repository like every other device catalogue, with a
  test that compares its full content rather than only counting entries.
  No change to the discovery payloads your broker receives.

## 0.66.1

- Fixes a gap in the new device wizard for setups that talk to the daemon
  over its API rather than over MQTT: those saw a device as soon as it was
  accepted, before you had released it. The daemon now tells them which
  devices are still being onboarded, and announces the release when it
  happens. Nothing changes for MQTT setups, and nothing changes if you do
  not use the wizard.

## 0.66.0

- New devices go through a short wizard before they show up in Home
  Assistant. Pair the device on the CCU, confirm it with a name, then give
  it its room — and only when you finish does it appear in Home Assistant,
  on your Matter controller and on any webhook. That order matters: an
  ecosystem that sees a device before you have named it keeps the unnamed
  ids, and renaming afterwards does not fix them.
- Only devices you pair from now on go through this, and only with "delay
  new device creation" switched on. Everything already in your setup stays
  exactly as it is.
- The web UI walks you through it: the device shows up in the inbox, you
  confirm it with a name, give it a room, and press Release when you are
  done. Until then it is yours to configure and nobody else's to see.

- "Delay new device creation" now actually holds devices back. Until now a
  device you had not accepted reappeared — fully set up — after the next
  restart, and its inbox entry was gone. The decision is remembered now:
  a device you pair on the CCU waits in the inbox, is not usable anywhere,
  and only becomes a real device when you release it. You give it its name
  and room in that same step.
- Switching the setting off releases everything still waiting, rather than
  leaving devices stuck in the inbox.

## 0.65.4

- The device inbox no longer shows every paired device as waiting for
  approval. If you had "delay new device creation" switched on, your whole
  installation appeared in the inbox while the same devices were also
  listed and working normally. The daemon was not writing device
  descriptions to its cache, so it could not tell a device it already knew
  from a genuinely new one. One restart is enough — the cache refills and
  the inbox empties by itself.

## 0.65.3

- Documentation fix in the published API description only; the daemon
  behaves exactly as 0.65.2 did. The device-created event was still
  described by its old behaviour and listed a status value that does not
  exist, which could mislead anyone writing a client against it.

## 0.65.2

- A CCU reconnect no longer reports every paired device as newly created.
  The CCU re-announces its whole inventory whenever the connection comes
  back, and the daemon passed that on as one creation event per device;
  clients watching for new devices saw the entire installation arrive
  again. Only a device the daemon did not already know is announced now.
- Clients are told when their login expires. The identity endpoint and the
  login response now carry the session's or token's deadline, so a
  long-running client can renew before it is disconnected instead of
  finding out through a failed request.
- The Config UI warns you 15 minutes before your session ends, instead of
  dropping you on the login screen in the middle of what you were doing.
  Sessions run for a fixed 12 hours and clicking around does not extend
  them. Running the add-on behind Home Assistant Ingress? Nothing changes —
  that login has no expiry and the banner never appears.

## 0.65.1

Matter accessories now match what the specification says a device of their
type looks like, which is what the ecosystems check them against.

Thermostats no longer serve temperature and humidity as their own readings —
the specification has a thermostat consume those from elsewhere, and both
values already reach your Home app as separate sensors. Metering plugs gain a
second accessory carrying power, voltage, current, frequency and consumption,
because that is where those readings belong; they also now report voltage,
current and frequency for real instead of leaving them blank. Battery levels
move onto the device's own accessory rather than a nameless extra one.

Paired metering plugs and battery devices re-learn once after updating: a plug
gains an accessory, a battery device loses an empty one. Your device selection
is unaffected.

Amazon Alexa recognises a bridged accessory only by the clusters its device
type declares, so each of these cost visibility there before.

## 0.65.0

Derived sensors can now reach Matter. Apparent temperature, dew point,
enthalpy, frost point and the rest are calculated by the daemon rather than
read from the device, and until now they were offered in the exposure list and
then silently dropped — the switch that admits them existed in code with no way
to turn it on. `north.matter.include_measurements` is that switch, off by
default so a controller does not turn one wall thermostat into a row of
sensors.

Two subsystems could previously fail leaving nothing but a boot warning: the
Security & Safety domain, which then answered as if the installation had no
sensors, and the mDNS advertiser, whose failure stops Matter pairing by QR code
while every other surface looks healthy. Both now report on the health page.

Clients gain four capability tokens for surfaces they could not discover — the
raw MQTT plane, the inbound webhook endpoints, diagrams, and the
persistence-backed admin surface.

## 0.64.2

The composition root now states its wiring as data, so the daemon can be
asked what it actually wired instead of the answer living in comments. Two
long-standing defects are fixed with it: a CCU backup restore left the daemon
serving the configuration it had just replaced — not until the next restart,
but for good — and saving the MQTT settings reported success while the running
bridge kept the old topic base and plane toggles until a restart. Saving a
settings section now says whether the daemon took the change.

## 0.64.1

A correction to the published API description, for the benefit of programs
that talk to the daemon rather than of the add-on itself. Nothing changes in
Home Assistant, the Config UI or on your devices.

- A value the daemon was already sending on its live event stream — a
  reading converted into the unit it is displayed in — is now part of the
  documented interface, so other software can actually read it. Without
  that, a client had to keep showing the value it read when it started up.

## 0.64.0

Three things you asked for, and the two fix rounds that never shipped on their
own:

- **The Backups page says where the backups are.** On a CCU install the
  archives go to the CCU's own backup target — a USB stick, or whatever you
  set as the backup path — and until now nothing told you which. The page now
  names the directory, how many archives are in it and how much room they take.
- **Backups can be deleted.** One button per archive, with a confirmation that
  names the file. Previously only the automatic rotation ever removed one.
- **You can see when the daemon itself is gone.** A CCU reboot, an add-on
  restart or a crash used to leave every entity merely "unavailable" with
  nothing saying why. There is now a "Daemon connection" sensor over MQTT, the
  daemon announces its shutdown over the WebSocket so clients know it is a stop
  and not their network, and the Config UI's connection badge says so too.
- **A garage door's ventilation position is selectable.** Vent-capable drives
  (HmIP-MOD-HO, HmIP-MOD-TM) get a select with closed / ventilation / open.
  Note: paired Matter garage doors have to be re-added once.

- **A CCU backup no longer leaves a copy lying on the CCU.** Triggering one
  through the "Backup erstellen" entity left several megabytes in the CCU's
  temp directory until the next backup overwrote them.

Two fixes that only show up when the daemon starts or when a Matter controller
pairs:

- **Devices no longer go unavailable for a moment on every restart.** Bringing
  an interface up was misread as the CCU dropping out, so the daemon
  reconnected it — and reported the whole fleet offline and back again while it
  did. Home Assistant entities went unavailable on each restart.
- **Apple Home and Google Home get the start-up events they wait for.** The two
  events a controller reads right after pairing were being pushed out of the
  bridge's event buffer by the very reconnect above, which could leave the
  bridge showing as added but not supported.

Classic BidCos thermostats. What you will notice:

- **Classic HM-CC-TC wall thermostats show a temperature again.** Their
  thermostat entity had neither a current nor a target temperature, and setting
  one did nothing — the values were looked for under names and on a channel this
  device family does not use.
- **HM-TC-IT-WM-W-EU and HM-CC-VG-1 show their humidity** on the thermostat
  entity.
- **A thermostat's target temperature reaches the web UI right away** instead of
  waiting for the next unrelated reading from the same device.

## 0.63.0

The smaller findings behind the 0.62.0 audit fixes. What you will notice:

- **Channel configuration saves again.** Almost every parameter the
  configuration dialog offered was refused with "parameter hidden".
- **Percentages show the real number again.** A dimmer at 42 % was displayed as 0.42 % in the web UI — brightness, blind and slat positions, colour saturation and similar readings were all a hundred times too small. Home Assistant was never affected; this was the daemon's own interface.
- **A CCU backup is no longer created twice.** It also stops leaving a multi-megabyte leftover file on the CCU, and takes roughly half as long.
- **Downloaded CCU backups no longer end up inside the CCU's own backups.** Installed as CCU add-on software they were stored in a directory the CCU packs into every backup, so each backup carried all earlier ones and the storage filled up. They now go where the CCU keeps its own backups, or, failing that, are excluded from them.
- **A configuration entity keeps the value you set** instead of snapping back to
  what it had at start-up.
- **Colour changes made at the wall reach Apple Home and Google Home.** Only
  brightness and on/off used to be reported.
- **Update entities show an install in progress**, and a valve or dimmer level
  shows as a percentage rather than a fraction.
- **The web UI stops throwing away unsaved edits** when you switch language,
  tick expert mode, or change tab — and it asks first.
- **Removing a CCU removes its settings with it.** Adding it back under the same
  name used to bring back the old hidden channels, recording overrides and
  Matter exposures.
- **On real CCUs:** alarm system variables report their state, assigning a
  channel to a system variable works, renaming a device or channel works,
  suppressed service messages are shown, and programs report when they last ran.
- Several thermostat, blind, light and display commands sent values the device
  does not accept — a week program that stayed in manual mode, a temperature
  clamped below what the device allows, an on-time written to a parameter no
  device has, display icons that do not exist.

## 0.62.0

The critical and high findings of a full-codebase audit. What you will notice:

- **Your entities stop lying when the CCU is down.** An unreachable CCU used to
  leave every device showing "online" with its last value frozen; interfaces,
  devices, MQTT availability and Matter now all report the outage, and a device
  the CCU cannot reach goes unavailable on its own.
- **Door and window contacts show open/closed** instead of "unknown".
- **Hub entities (system variables, programs, pairing mode) stop vanishing after
  a restart** — the clean-up pass was deleting entities the add-on was still
  publishing.
- **MQTT reconnects after you reload it.** Reloading the MQTT settings used to
  leave the connection unable to recover, so the next broker restart took every
  entity down until you restarted the add-on.
- **A CCU you add while it is running keeps updating.** Its system variables,
  programs, service messages and pairing state used to freeze at the values they
  had when you pressed save.
- **Channel configuration can be saved again.** Almost every parameter the
  configuration dialog offered was refused with "parameter hidden".
- **Alarm:** a CCU reboot no longer counts as losing the central (no fault entry
  per armed zone, and no siren if you configured that policy); stopping the
  add-on now switches smoke-detector sounders off instead of leaving them
  sounding; and a sensor whose device disappears from the CCU no longer lets a
  zone report itself ready to arm.
- **Logging out really ends the session**, including with an external login
  provider, and an expired session or API token can no longer keep issuing
  commands over an open connection.
- **Upgrading a very old installation** (first started before v0.26) no longer
  disables Basic and Bearer authentication, which broke the CLI, Node-RED and
  every REST automation while the web UI kept working.
- **CUxD entities survive the upgrade** instead of being replaced by duplicates.
  If you already upgraded to 0.61.3 or 0.61.4 and restarted Home Assistant, the
  orphaned copies have to be deleted by hand.
- **On real CCUs:** alarm system variables report their state, assigning a
  channel to a system variable works, renaming a device or channel works,
  suppressed service messages are shown, and programs report when they last ran.
- **Matter access control now denies by default.** A bridge without stored
  access-control entries refuses operational requests rather than allowing them.
  Pairing and already-paired controllers are unaffected.

## 0.61.4

Follow-ups to the 0.61.3 audit:

- **Weekly-profile switches on classic-RF thermostats (HM-CC-RT-DN,
  HM-TC-IT-WM-W-EU, …) work again** — selecting a week program reaches the CCU
  instead of being silently rejected.
- **Install-mode ("pairing") sensors show the right state on start** instead of
  staying blank until the next pairing window.

## 0.61.3

A full-codebase audit fix wave. Highlights:

- **Security hardening.** Password guessing over HTTP Basic is now rate-limited
  like the login page, logging out closes the account's open connections, and a
  system-variable value can no longer smuggle a script onto the CCU.
- **MQTT / Home Assistant.** Fixed the per-interface connectivity sensors
  (a dead duplicate per radio), select/enum controls that sent the wrong value,
  and two CCUs merging into one device card; a backup no longer loses its
  measurement history.
- **Alarm.** A code-free master disarm and a correct PIN no longer lock the
  keypad, and a siren that failed to sound stays flagged.
- **Config UI.** No more silently lost edits in Navigation & views, a live log
  that stops after a restart, or a schedule editor stuck at 24 entries.
- **Honest status.** The "Systemzustand" and connectivity sensors show
  "unknown" during a CCU outage instead of a frozen last value.

## 0.61.2

- The "Systemzustand" diagnostic sensor now shows the real health value
  instead of a constant 0 %. (The 0.61.1 fix reached the wrong internal
  tracker; it now reads the CCU's own health score.)

## 0.61.1

Three fixes for the "Homematic(IP) Local for OpenCCU" integration:

- An OpenCCU already added to Home Assistant is no longer offered as a new
  discovery on every restart (the advertised CCU serial now matches the one
  the integration keys on).
- The per-interface connectivity sensors no longer show "disconnected"
  permanently — their value now lines up with the interface list the sensors
  are built from.
- The "Systemzustand" diagnostic sensor no longer shows "unknown" — the daemon
  now produces the system-health value it reports.

## 0.61.0

The follow-up to the 0.60.0 audit — a fresh full-codebase pass, three defect
waves, and an adversarial review that reverted the regressions the fixes
themselves introduced. What you are most likely to notice:

- **Security.** Revoking an API token now closes the WebSocket sessions it
  had opened; a channel locked against control writes is now honoured on
  every path (including MQTT and the SPA tiles); HTTP Basic no longer
  bypasses CSRF; a wrong alarm code aimed at an already-disarmed zone can no
  longer lock out the code plane.
- **Data integrity.** Importing a default (redacted) config export no longer
  wipes your stored secrets and CCU passwords; `backup restore` clears the
  stale write-ahead log so it cannot bleed into the restored database.
- **Home Assistant discovery** no longer creates entities that stay
  permanently unavailable — turning discovery on now brings up the state
  plane those entities need, and the first-run wizard's MQTT step actually
  enables the bridge.
- **Alarm.** A disarmed zone with an open window no longer reports ready after
  a restart, so it can't be armed with a contact standing open.
- The Matter fabric list shows each controller's exact 16-digit node id
  instead of a rounded number, and a CCU that cannot be reached now says
  *why* (rejected credentials vs a network outage).

Under the hood: the MQTT transport moves to `go-mqtt` v1.3.0 (flapping
connections back off, keep-alive-0 disables pinging). Note for API clients:
the north-bound contract version moves to 6.0.0 — no add-on behaviour
changed, the spec now matches what the daemon already did.

## 0.60.0

A maintenance release built from a full audit of the code base. Every one
of the 272 defects it works through was confirmed by a second reviewer
whose job was to disprove it. The ones you are most likely to have been
affected by:

- **Device settings never reached the device.** Changing a single
  configuration value in the channel editor — a low-battery limit, a
  logging interval — was sent to the wrong parameter set and rejected by
  the CCU, so the save failed with a generic error. Entering a whole
  number where the device expects a decimal failed the same way, while
  the same field with a decimal saved fine, which made it look like the
  device was at fault.

- **The interface connectivity display never worked at all.** No
  per-interface state appeared on the API, on MQTT or in the web
  interface, and a radio that died mid-flight left every sensor behind it
  looking alive — including in the alarm system's sensor view.

- **A refused arming attempt told nobody.** If a nightly automatic arm
  was blocked by an open window, nothing was published anywhere.

- **A smoke alarm reported carbon monoxide** to Matter controllers on
  devices that have no CO sensor at all.

- **Diagnostics went blank exactly when the daemon was unhealthy**, and
  the support archive it produces was missing all CCU-side logging.

- **After any brief connection drop the web interface kept showing
  pre-outage values** behind a green connection indicator, because it
  never resumed the event stream.

- **Clearing the caches did nothing** for a CCU added while the daemon was
  running, and reported success anyway.

- Security: bearer tokens were compared on only part of their value; the
  assistant interface let a read-only account reach write tools and the
  audit log; the Matter commissioning code was readable by any signed-in
  account; and `config export` wrote the MQTT, OIDC and Matter passwords
  in clear text even without `--include-secrets`.

Two changes you may notice if you use the assistant interface: it now
requires an operator-role token for the write tools (a read-only token
used to reach them, which was the defect), and the Matter commissioning
code is readable by administrators only.

Also includes the earlier pre-release comment review, which corrected 22
inaccurate code comments and changes no behaviour.

## 0.59.1

A maintenance release built from a full review of the code base. It fixes
136 confirmed defects; the ones you are most likely to have been affected by:

- **The alarm system could lock up for good.** If any zone had a
  notification output enrolled, the first sensor that tripped froze the
  alarm engine permanently — no siren state change, no further sensor
  handling, and disarming or silencing stopped responding too. Only a
  restart recovered it.

- **The daemon could die outright** when the boot-time discovery pass ran
  at the same moment a CCU pushed an event. The process exited; the
  supervisor restarted it.

- **A CCU added while the daemon was running was only half connected.**
  Its devices appeared and its values flowed, but measurement history
  stayed empty forever, no webhook was ever sent for it, scheduled backups
  skipped it, and several live update channels never carried its events.
  A restart made it all work, which made the problem look like a glitch.

- **A password reset did not always end the sessions it was meant to end.**
  If the account had been signed in with different capitalisation than it
  was stored under, the old session kept working until it expired on its
  own. Deleting the account had the same gap.

- **Entities that never worked in Home Assistant.** For any CCU whose name
  contains a space, dot or umlaut, several entities were announced on one
  topic and published on another, so they stayed unavailable forever.
  The cover buttons sent the wrong command entirely: Open and Close both
  triggered Stop.

- **Matter: one controller could inherit another's permissions.** Within a
  short window, a second controller could be matched by access rules
  written for the first. Aborted pairings also leaked session slots until
  no controller could connect at all.

- **The Config UI could act on the wrong device.** Opening a second device
  from a link or the address bar left the previous device's data on screen
  while the address bar showed the new one — and rename, delete and
  parameter saves went to the device that was still loaded.

- **A siren left sounding across a restart was ignored.** After a restart
  the alarm engine reads which sirens are running: one in an armed zone
  becomes a triggered incident, one in a disarmed zone is switched off.
  That check ran before the CCU had answered with a single device, so it
  found nothing and never ran again. A siren still sounding was neither
  adopted nor stopped, and nothing was logged.

- **A siren that failed to fire did so quietly.** A failed output command
  — an activation during an alarm, a stop, a test — now leaves a journal
  entry and marks the alarm system unhealthy. A failed test reported an
  error to whoever pressed the button and nothing else, while successful
  tests were journalled: the record of a siren sweep listed only the
  outputs that worked.

- **The siren tone you pick in Home Assistant now reaches the device.**
  The tone selector was decoration: the choice was dropped on the way in
  and the siren fired with its default, which on an HmIP-ASIR is the
  value that silences it. Sound-player soundfiles had the same problem.
  Siren tones and light effects are also translated now instead of
  showing raw device tokens; the old token still works in automations.

A CCU name containing characters other than letters, digits, hyphen and
underscore is now rejected at start-up instead of being accepted silently.
Such a name produced a callback address the CCU could never reach, so the
installation received no events at all. Rename the CCU in the add-on
configuration to start again.

## 0.59.0

- **Matter diagnostics in the Config UI.** A new Diagnostics tab shows
  why a controller might not find the bridge (missing discovery
  subtypes, container-only addresses, a non-standard commissioning
  port), what the topology looks like from a controller's side, and
  which of your paired ecosystems will refuse a device type you exposed
  — including the one that makes Alexa drop the whole bridge.

- **New: see whether a Matter controller is still talking to the
  bridge.** The API now reports every open Matter session with how long
  the controller has been quiet and how many subscriptions it holds — a
  controller that vanished without closing its session previously looked
  healthy from every angle, and showed up only as entities that stopped
  updating.

## 0.58.6

- **A second CCU no longer loses its virtual-remote entities.** Virtual
  remotes, internal devices and the hub have the same address on every
  CCU, so only the CCU serial separates their entities — and it was not
  always known when they were announced. Two CCUs then announced the
  same entity, and Home Assistant kept only the first. Single-CCU setups
  were never affected. Announcements already on the broker are cleaned up
  on the next start — nothing has to be deleted by hand.

- **Tunable-white dimmers (HM-LC-DW-WM, HM-DW-WM) report and accept a
  colour temperature.** These lamps express the white point as a second
  dimmer channel and have no colour-temperature parameter, so the setting
  was missing entirely on them.

## 0.58.5

- **Dimmers and covers report their group brightness again**, and RF
  colour dimmers their effect list — both were read from the wrong
  channel, or in a shape no device uses.

- **An RGBW light knows which mode it is in.** HmIP-RGBW, HmIP-LSC and
  HmIP-DRDI3 report their operating mode on channel 0; the light looked
  for it on its own channel and fell back to plain brightness, so a lamp
  in RGB or tunable-white mode advertised the wrong capabilities.
- **A key-matic reports its turning direction again**, the sound player
  its selected sound file, and the display its burst-limit warning.

- **A siren can be silenced again.** Switching a siren off wrote an empty
  alarm selection, which the CCU rejects; switching it on without naming a
  tone sent no selection at all, so the device repeated whatever was set
  last — possibly the disable tone. Both commands now name the value they
  mean, and the optical channel gets its own disable value instead of the
  acoustic one. The smoke detector's and garage door's commands, and the
  sound player's repetitions, were missing for the same reason.

## 0.58.4

- **A parameter no longer arrives in Home Assistant under two different
  names.** The same data point was called "Frostschutz" over the REST
  drop-in and "Frostschutz ch1" over MQTT discovery, because the MQTT
  path re-decided when to append the `chN` channel marker and got it
  wrong for parameters that sit on several named channels (for example
  FROST_PROTECTION on an HmIP-BWTH).
- **Enum values are shown in your language over MQTT.** Selects and enum
  sensors published raw CCU tokens (`auto_mode`) and relied on Home
  Assistant translating them, which it cannot do for discovered MQTT
  entities. Options now carry the same labels the Config UI shows
  ("Automatik", "Manuell"), and writing still reaches the device.
  Automations comparing a state against a raw token need to compare
  against the label instead.

## 0.58.3

- **Saving a schedule no longer shortens its switching durations.** The
  CCU stores a duration as a time base plus a factor, and the editor
  rendered that pair rounded — 65 seconds came back as "1min". What is
  displayed is what the next save writes back, so opening a schedule and
  saving it unchanged cut the duration to 60 seconds.
- **Door locks and long switching durations reappear in week profiles.**
  The week-profile surface silently discarded every entry it could not
  re-validate: every lock entry set to "until further notice" and every
  switching entry whose duration sits on a coarse time base, such as
  12 minutes. They were on the device; they were missing here.
- **A fixed-time entry no longer claims a sunrise.**
- **Week profiles keep every entry past the 24th.** Switching, dimming
  and blind channels carry 75 schedule groups, and only 24 were
  evaluated. A longer schedule built on the CCU arrived here truncated
  and could not be saved back.
- **The MQTT "reset motion" button is findable and translated.** Home
  Assistant filed it into the collapsed configuration section of the
  device page, and its name was half English ("… — reset motion").
- **Sunday works in device week profiles again.** The weekday mask was
  read with Sunday on the wrong bit. A schedule set on the CCU for
  Sunday arrived with no weekday at all, and one saved here never fired
  on a Sunday — both unnoticed, because every other day was correct.

## 0.58.2

- **Week-profile cells on the "hidden parameters" screen** are filed as
  week profiles again. Two thirds of them ended up under "MASTER
  setting", which put them in the open list instead of the collapsed
  category.
- **Badges name the rule instead of its category**: "Name prefix" now
  reads "Prefix `STATUS_FLAG_`".

## 0.58.1

- **The motion-detector reset from 0.58.0 now actually works.** No
  reset button ever appeared, and arming never cleared anything: the
  daemon looked for the reset parameter in the wrong internal shape, so
  it found none of them and reported that no detector was resettable.
  If you saw the feature announced but never a button, this is why.
- **Presence detectors (HmIP-SPI) are included.** They use a different
  reset parameter than motion detectors and were skipped entirely.
- **The Security & Safety panel's link to the alarm panel** moved into
  the header toolbar, matching the link in the opposite direction, and
  no longer appears twice on the same screen.

## 0.58.0

- **Triggered motion detectors can be reset — per zone or all at
  once.** A motion detector holds its "motion" flag until its own
  blocking time expires, and while it does the sensor reads as open and
  can block arming. The alarm overview now offers a reset next to each
  affected zone and one in the toolbar; both appear only while a
  detector is actually latched, and both name how many they would
  clear.

- **Arming clears them automatically.** Activating a zone writes the
  reset to its latched detectors before the exit delay starts. It does
  not override the readiness check: a detector that reports because
  somebody is moving in the room still blocks the arm, exactly as
  before.

- **Available on the other bridges too.** Home Assistant gets a reset
  button and a "triggered motion detectors" counter per zone (and for
  the whole system); REST gains `POST /alarm/zones/{id}/reset-motion`,
  `POST /alarm/reset-motion` and `GET /alarm/triggered-motion`; MQTT
  accepts `RESET_MOTION` on the alarm command topic. Every reset is
  recorded in the alarm journal.

## 0.57.2

- **The Config UI no longer loses its live connection when Loom
  restarts.** The start-up data burst overran the connection's buffer
  and the daemon closed the socket; on a large installation that hit
  every open browser tab. Loom now tells the page to refresh its data
  instead, and the page reloads what it shows.
- **Loom advertises its CCU serial numbers on the network again.** On
  every installation configured through the web UI (rather than a YAML
  file), the announcement crashed internally the moment a CCU finished
  starting, so other tools could not tell Loom's CCUs apart during
  discovery.
- **A quieter log.** A CCU that is still booting answers the first
  requests with an error and slowly; both were reported as faults even
  though Loom retries and recovers on its own. The same goes for the
  first page load of the web UI, which asked for settings the user had
  never saved.

## 0.57.1

- **Restarting Loom no longer triggers your button automations.** A
  button that had been pressed once was replayed as a fresh keypress on
  every restart, so any automation listening for it ran again. Buttons
  now only report presses that actually happened.
- **The duty-cycle and carrier-sense readings for BidCos interfaces are
  back.** The periodic query asked the CCU under the wrong interface
  name and failed every time, leaving those fields blank in the
  interface list.

## 0.57.0

- **Groundwork: Loom now tells clients where its own interface can be
  reached.** If you set a public address under Settings (for a reverse
  proxy), other software can ask Loom for it instead of guessing. The
  Home Assistant integration will use this to link its device pages
  straight to Loom. Nothing changes for you in this add-on.

## 0.56.0

- **New: the reduced view is now limited to Home Assistant.** If you
  turned on "Embedded in Home Assistant", the trimmed menu used to apply
  everywhere — including when you opened OpenCCU-Loom's own address in a
  browser. It now applies where Home Assistant shows the interface, and
  a direct visit gets the full menu back. The point of hiding is that
  Home Assistant already offers the same editor; if you deliberately
  open Loom itself, that reason does not apply.

  You can change this under **Settings → Navigation & views** →
  "Where does the embedded mode apply?". Pick "Everywhere" for the
  previous behaviour.

## 0.55.3

- **Fixed: the "Schedules" and "Direct links" lists no longer offer a
  jump that leads nowhere.** If you switched off "Configure → Schedule"
  (or "→ Links") under **Settings → Navigation & views**, the entries in
  those lists still linked to the device — and landed on a page where
  that tab was gone. The lists themselves stay: they answer *which*
  devices have a program, which you cannot see anywhere else. Their
  entries simply stop linking, and a line above the list tells you why
  and where to change it.

  The editor now says so on both sides too, so you can see the effect
  where you make the change.

- **Fixed: a note in the view editor described a rule that no longer
  exists.** The text still claimed that certain rows also control
  whether Home Assistant may make changes. That rule was removed in
  0.55.2; the sentence is now gone as well.

## 0.55.2

- **New: a "Schedules" list.** It shows every device that has a week
  program — thermostats as well as switches and covers with a week
  profile — across all connected CCUs, and takes you straight to the
  device's own editor. Until now you had to open each device to find
  out whether it had a program at all.

- **Changed: hiding a view is only about the menu.** An earlier build
  also blocked changes from Home Assistant on hidden views. That never
  applied to the Home Assistant integration itself, blocked nothing an
  administrator could not do anyway, and mainly caused confusion — so it
  is gone. Hiding a view now does exactly what it says: it removes it
  from this add-on's own interface.
- **Fixed: in Settings → Navigation & views, some entries were named
  differently than in the navigation itself** — the CCU list appeared as
  "Fleet", variables as "System variables", and a dozen more. The editor
  now uses exactly the names the navigation uses.

## 0.55.1

- **Fixed: with more than one CCU, the embedded mode hid configuration
  you could not reach anywhere else.** Home Assistant handles one CCU per
  entry, so for the CCUs you did not add there, this add-on's own
  interface is the only place to configure devices. Device configuration
  and CCU management are therefore shown again by default as soon as
  more than one CCU is connected — you can still hide them under
  Settings → Navigation & views if you want to.

## 0.55.0

- **New: you decide which views the configuration UI shows.** Under
  **Settings → Navigation & views** an administrator can switch off any
  view, settings tab or device tab that this installation does not need —
  the alarm panel in a household that never uses it, the charts when
  history recording is off, and so on. Every row shows the default it
  deviates from, and a single button puts everything back.
- **New add-on option `ui_embedded`.** Turn it on when the
  Homematic(IP) Local integration uses *this* add-on as its backend: the
  configuration UI then stops offering a second copy of what Home
  Assistant already provides — its own login and user administration, the
  CCU connection, the device parameter and link editors, Matter, and the
  energy charts — and it refuses those changes coming from Home Assistant
  rather than letting two panels edit the same thing. Off by default,
  because running this add-on does not necessarily mean the integration
  uses it.
- **The online documentation is easier to navigate.** The architecture
  decision records are now part of the published site instead of being
  linked out to GitHub, the pages that referred to them no longer lead to
  dead links, and the internal engineering notes have moved out of the
  published tree so what you find on the documentation site is written for
  you rather than for contributors. Several pages that had fallen behind
  the software — the readme's version, the Matter conformance page, the
  roadmap — were corrected.

## 0.54.7

- **Fixed: the "Change history" page in the configuration UI stayed
  empty and stuck on "Loading…".** Several entries written in the same
  second by one action collided with each other and stopped the page
  from rendering; the data was there the whole time. The history now
  lists every entry again, and expanding one no longer expands another.

## 0.54.6

- **Fixed: pressing a virtual-remote button in Home Assistant did
  nothing on the CCU.** The virtual remote (HmIP-RCV-50) is the one
  device whose CCU address is mixed-case, and the MQTT command path
  sent the upper-cased spelling from the topic — the CCU rejected every
  press as "Invalid device". The address is now resolved against the
  device model before writing, so HA button presses trigger the CCU key
  (and any programs bound to it) again.

## 0.54.5

- **Fixed: thousands of phantom configuration entities in Home
  Assistant and a flooded MQTT broker.** A start-up race published
  every device's entire MASTER configuration paramset (week-program
  tables, router tables — ~1,100 entries per HmIP-PSM on recent
  firmware) plus normally-suppressed parameters, retained, on every
  boot. The snapshot now waits for each CCU connection to finish its
  bring-up, and two clean-up sweeps evict everything earlier versions
  left on the broker — existing installations come clean within one or
  two restarts, no manual broker clean-up needed.

## 0.54.4

- **Fixed: the Security overview said "Alarm" when nothing had
  happened.** A door, window or motion detector reporting while the
  alarm system was **disarmed** pushed the whole Security domain to
  "Alarm" — a tilted window was enough. Whether a detection is an alarm
  depends on whether you asked to be protected, so it is now judged
  against the arm state of the zone the detector sits in: armed (also
  during the entry/exit delay, or while an incident runs) still raises
  the alarm, disarmed reports it as information. Smoke, gas, carbon
  monoxide, water and panic escalate regardless, as before. If the arm
  state cannot be determined, the overview says so with a warning
  instead of claiming all-clear.

- **Fixed: the Config UI used old names for the hazard classes.** It
  still showed "Intrusion" where the rest of the system already said
  "Opening or motion detected" — the old name claimed a burglary the
  sensor never reported. All nine class names now read the same in the
  Config UI, in Home Assistant and over MQTT, in English and German.

- **Fixed: every active class looked like an emergency.** A class tile
  was painted red and labelled "1 active" whatever it meant, so "Battery
  low" looked like a fire. Tiles are now coloured by how serious the
  detection actually is, and a harmless one reads "Reporting: 1" instead
  of borrowing the alarm's words.

- **New: each hazard class publishes its own severity** over MQTT and
  the API, so an automation can act on "is this worth waking someone"
  without rebuilding that judgement itself.

## 0.54.3

- **Fixed: CCU programs executed on their own.** With the MQTT bridge
  active, every WebUI program ran twice on each daemon (or CCU) restart
  and once more whenever a program was created or edited — deactivated
  programs included. The bridge mirrored program state onto its own
  MQTT trigger command topic and then answered its own message with a
  program execution. Program state now stays on the state topic, stale
  mirrors are cleaned off the broker automatically, and triggering a
  program over MQTT keeps working as documented.

- **Fixed: without an MQTT broker, the web UI missed value-freshness
  updates.** Installations running the daemon without MQTT never
  received the "value confirmed live / value went stale" refresh pushes
  in the UI. They arrive now.

- **Fixed: a heating schedule's base temperature could change between
  restarts.** When two temperatures occupied the same total time in a
  weekday schedule the daemon picked one at random; it now always picks
  the one whose period starts earliest.

- **Fixed: backup errors named the wrong cause.** "not implemented in
  MVP" now reads "no central registered" or "no storage configured" —
  the condition that actually holds.

- **Fixed: a keypad or lock access code was written to the audit log in
  cleartext.** Setting a code through the paramset editor stored the
  code itself in the daemon's audit database for 90 days. Credential
  parameters now record that they were changed, without the value;
  ordinary settings keep showing their before/after values.

- **Fixed: daily and monthly energy totals were shifted by your
  timezone.** Buckets were cut on the UTC calendar but labelled with
  local dates, so consumption just after midnight counted towards the
  previous day. Days and months are now local calendar buckets, and a
  daylight-saving day stays a single bucket. Existing daily figures are
  rebuilt automatically from the hourly data. If you run the add-on in a
  container, make sure it carries your timezone.

- **Fixed: a CCU added while the daemon was running re-read its whole
  device inventory over the radio after every restart**, because it was
  never written to the local cache. Added CCUs now cache like configured
  ones.

- **Fixed: switching the measurement history off stopped the cleanup
  too**, so the database stayed at its full size instead of shrinking.
  Old data is now evicted whether or not recording is on.

- **Fixed: a damaged backup could be uploaded to the CCU.** A truncated
  or corrupt archive was sent to the CCU, which then started a restore
  and rebooted. Archives are checked first. A failed download also no
  longer lands as a normal-looking `.sbk` file.

- **Fixed: a slow MQTT broker could freeze event delivery for every
  CCU**, because the hub publishes ran on the same thread that
  distributes events. They now run on their own worker.

- **Fixed: the "restart required" banner could stay up forever**, or
  appear without a reason, for settings that come from `config.yaml`.
  The Config UI now reads the same configuration the daemon runs on.

- **Fixed: the sidebar offered "Backups" to operators who are not
  admins**, who then got a permission error. The entry is hidden for
  them now.

- **Added: recovery progress in the diagnostics event stream.**
  Connection-recovery stage and attempt events now appear in the
  event-bus tap, so a reconnect no longer looks like a silent gap.

## 0.54.2

- **Fixed: "Einbruchalarm ausgelöst" appeared while the alarm system was
  switched off.** Any monitored door, window or motion detector reporting
  was enough to produce the message — including the one with the empty
  zone and mode ("In Zone  wurde ... (Modus )"). Only the alarm system
  itself reports a break-in now, and it knows the zone, the mode and
  whether it was armed. The "Öffnung oder Bewegung erkannt" sensor keeps
  working as before: it shows that a monitored detector is reporting,
  which is what you need before arming.

- **Fixed: alarm zones showed a blank state on the Security overview.** A
  zone that had not changed its arm state since the daemon started
  reported nothing at all, and the page showed a raw placeholder instead
  of "Disarmed" or "Armed".

- **The hazard entities are named after what they detected.** "Einbruch"
  became "Öffnung oder Bewegung erkannt": that sensor stands ON as soon as
  a monitored door, window or motion detector reports — including while
  the alarm system is off. Whether that is a break-in is what the alarm
  control panel says. The other classes were renamed to match ("Rauch
  erkannt", "Batterie schwach", …). Names only; nothing else changed.

## 0.54.1

- **Fixed: with MQTT switched off, the hub entities stopped appearing.**
  System variables, programs, the CCU device card, alarm and service
  messages, connectivity and install mode were all silently skipped, and on
  some paths the daemon could crash outright. Turning MQTT off is now
  simply off again.

- **Fixed: constant `binrpc callback` warnings in the log after updating.**
  CUxD kept a callback registration from the previous version, so every
  CUxD event arrived twice and the second copy was rejected and logged. The
  daemon now accepts the old registration as well. No values were lost —
  the log was just permanently noisy.

## 0.54.0

- **The Security & Safety views now follow the installation live.** The
  domain's hazard classes, zone states, faults and reports previously
  reached MQTT and the webhook plane but never the WebSocket, so the
  Security overview and the fault ledger showed whatever the state had
  been when you opened the page — an "ok" badge could sit there right
  through a running smoke alarm. Both surfaces now update the moment the
  daemon reports a change.

- A covert report (duress code, silent panic) reaches the new live plane
  only when `alarm.duress_visibility` is set to `full`, so a wall tablet
  cannot betray it. Notification via webhook and MQTT is unchanged.

## 0.53.1

- **Your service messages were missing entirely.** If any device channel
  carried two or more subsections (Gewerke) — a common setup — the whole
  service-message list arrived unreadable and was discarded, so the daemon
  showed none of them at all rather than one incomplete entry. All of them
  are back, together with the room, subsection and acknowledgeable
  information that had never been carried through.
- **"Which programs use this system variable?" answered nothing on some
  CCUs.** The daemon asked the CCU's own usage index, which is empty on
  some installations and reports that as "no program uses this variable"
  instead of as an error. Before deleting a variable you were therefore
  told it was unused, whether or not that was true. The programs are now
  read from the program rules themselves. Two cases stay invisible:
  references inside an else-if branch, and variables used inside a
  program that runs a script.
- **Alarm messages carry real timestamps now, and lost fields that were
  always empty.** An alarm entry comes from an alarm system variable that
  a program raises, never from a device, so its device name, address and
  room were blank in every case — they are gone. In their place the entry
  reports when the alarm occurred and when it last recurred. The device
  column disappears from the alarm list; if you read these entries through
  the API, the removed fields are a breaking change.
- **CUxD devices now report changes as they happen.** Until now a CUxD
  device only ever updated when the daemon went and asked — so a value could
  sit unchanged for minutes and any automation reacting to it fired late or
  not at all. CUxD announces its changes in a format the daemon did not
  recognise and silently threw away. It is understood now, and CUxD devices
  push like every other device.
- **CUxD no longer shows up as faulty when it is fine.** The system status
  reported CUxD as "connection lost: timeout" a few minutes after every
  start, greyed out its values, and never recovered on its own. Both causes
  are fixed: CUxD is now checked the same way as every other interface, and
  it can reconnect itself if the connection really does drop.
- **The daemon now cleans up after itself on the CCU.** When it disconnected
  from an interface it left the old registration in place and added a broken
  one, which made the CCU log a delivery error every 15 seconds until it was
  restarted. If you saw `XmlRpcClient error calling event(...)` lines in your
  CCU log, that was this. Restart the CCU once after updating to clear the
  entries left behind by earlier versions.
- **A fault reported by one of your devices never left the daemon.** When a
  smoke detector, water sensor or any other device reported an error, nothing
  arrived anywhere — no event, no message, nothing to automate on. A device
  with a fault looked exactly like a device reporting nothing at all. Faults
  now arrive like every other device event. Button presses were never
  affected by this.
- **The "Install" button on a device's firmware card did nothing.** Home
  Assistant showed it, and pressing it changed nothing at all — the
  command never reached the daemon. The card now shows the available
  firmware version without a button that promises an action it cannot
  perform. Installing a device firmware stays where it was already
  guarded: the OpenCCU-Loom web UI.
- **Corrected what the duress setting promises.** The help text for the
  duress and silent-panic visibility said the "hidden" level still
  delivers to the raw alarm topic. It never did — on that level, only a
  configured webhook is notified. If you rely on duress notifications and
  have no webhook, use the default level "notify_only". The text now says
  so in both languages.

## 0.53.0

- **Water and rain sensors show up properly again.** The config UI looked
  for channel names no CCU actually uses, so leak and rain sensors were
  missing their headline value and their quick-control tile. They now
  render like every other sensor.
- **A Security & Safety area in the web UI.** See at a glance what is
  wrong and what last happened, browse every sensor the system considers
  security-relevant — correcting it where it guessed wrong — and work
  through the open faults.
- **Security & Safety now appears in Home Assistant.** Its own device
  card with the overall state, a "something is wrong" flag, one sensor
  per hazard type your installation actually has, one per zone, and two
  event entities — one for hazards, one for faults — so you can route
  them to different notifications. Types you have no detector for are
  not created at all.
- **New: Security & Safety.** One place that answers what is wrong —
  smoke, water, gas, intrusion, sabotage, weak batteries, technical
  faults — per zone and per type, with a ready-made subject and message
  in German and English you can send straight to a messenger. It works
  with or without the alarm system.
- **Faults remember how long they have been there.** "Unreachable for
  three days" survives a restart, and you can acknowledge a fault
  without pretending it went away.
- **A smoke detector can no longer set itself off.** When the alarm
  system sounds a smoke detector as a siren for a burglary, the detector
  reports that state — and the engine used to read it back as smoke. You
  can now say exactly which values count as an alarm; leaving it unset
  keeps the previous behaviour.
- **Picking an alarm sensor is no longer free-hand typing.** The config
  UI offers the sensors a device actually has, with the right one
  pre-selected.
- **Alarm notifications now say what set the alarm off.** The
  notification output an operator enrols for a messenger carried no
  sensor identity at all. It now names every detector that fired — and
  every detector, not just the first: a second one going off while the
  siren already sounds used to leave no trace.
- **"Why can I not arm?" is answerable.** A failed arm now reports the
  reason per sensor (open, unreachable, sabotage, low battery) instead of
  an opaque internal id.
- Groundwork for the upcoming Security & Safety view: hazard and fault
  classification of smoke, water, tamper, battery and technical signals.

## 0.52.12

- **Program switches and system variables now update live.** The 0.52.10 /
  0.52.11 push fixes were wired up to a hook the daemon never armed at
  boot, so the announced events still never left the daemon: switching a
  program off in Home Assistant snapped back to "on", its "run now" button
  stayed pressable, and system variables kept their startup value until a
  reload. The hook is now armed at boot; toggles and value changes are
  confirmed immediately.

## 0.52.11

- **Button presses trigger automations again.** Pressing a remote or wall
  switch produced no event in Home Assistant — neither a device trigger nor
  an event entity — because the daemon reported the press only as a value
  change. Keypresses, impulses and device errors now arrive as the events
  they are, and a repeated press counts each time.

- **System variables update again.** Their values reached Home Assistant
  over MQTT but not over the REST/WebSocket connection, where they stayed on
  the value they had when the integration started — including after you had
  written one yourself. Templates and services read the correct value the
  whole time, which made the two disagree.

## 0.52.10

- **A deactivated program now greys out its "run now" button.** The CCU
  refuses to run a deactivated program, and the daemon knew that — but it
  never told anyone when the flag changed, so the button stayed pressable
  until the program next ran. Toggling a program, in Home Assistant or in
  the CCU WebUI, now updates both of its controls.
- Sensor values that the CCU has flagged as faulty are reported as
  unavailable on the push that carries them, instead of only when a client
  re-reads its catalogue.

## 0.52.9

- **A dew point derived from a broken thermometer now goes unavailable
  instead of showing a number.** Calculated sensors — dew point, frost
  point, enthalpy, apparent temperature, vapour concentration, battery
  level — are only available while the readings they are computed from are
  usable. A measurement the CCU has flagged, or one outside the range the
  device declares, takes the derived entity with it and releases it again
  once the reading recovers. The battery level is unaffected by a missing
  `LOW_BAT_LIMIT`; a sleeping device may never send one.

## 0.52.8

- The `INTERNAL` marker's description in the CCU editor no longer talks
  about programs when you are looking at the system-variable list.

## 0.52.7

- **A program's "run now" is greyed out while the program is deactivated.**
  The CCU refuses to run a deactivated program, so offering the control
  promised something that could not happen. Over MQTT a program now has
  two controls — a switch for active/inactive and a button to run it —
  where it previously had one switch that ran the program. **If an MQTT
  automation used that switch to trigger a program, point it at the button
  or the `…/trigger` topic.**

- **New system variables and programs show up within 30 seconds.** They
  previously took up to 5 minutes to appear after being created on the CCU.

- **The `MQTT` marker is gone from the CCU editor.** It came from the Home
  Assistant integration, where it steers an MQTT hand-off; this daemon's own
  MQTT bridge publishes every system variable and program regardless, so the
  marker did nothing here. A stored value is dropped when the editor opens.

## 0.52.6

- **Profile detection follows the CCU again.** The bundled profile data was
  older than the CCU firmware: since 3.89.5 eQ-3 allows only one value for
  a long-press action where it previously allowed two. Affected direct
  links may now show a different profile than before — the one the CCU's
  own WebUI shows.

- **The profile dropdown shows umlauts.** 0.52.5 fixed only part of the
  path; the link editor reads its profiles from a different place, which
  still displayed *Bew&auml;sserungsaktor*.

## 0.52.5

- **Profile names and descriptions show umlauts again.** They came from the
  CCU WebUI as HTML fragments, so *Bewässerungsaktor* was displayed as
  `Bew&auml;sserungsaktor`.

## 0.52.4


- **The valve-opening level of a radiator thermostat no longer appears
  twice.** The read-only sensor lost part of its identifier on the way out
  of the daemon, so Home Assistant created a second entity beside the one
  it already had. Both now match again — the stale duplicate (suffixed
  `_2`) can be deleted.

- **The marker checkboxes in the CCU editor now say what each marker does.**
  They showed four bare codes with no explanation. Each one now carries its
  effect inline, above a note that markers steer *how* an entry arrives —
  they do not decide whether it is imported.
- `HAHM` is no longer offered for programs. It makes a system variable
  writable, and a program has no value to write.

## 0.52.3

- **Programs appear again.** The CCU marks most ordinary programs as
  "internal" — on a typical installation 38 of 40 — and those were only
  delivered when the `include_internal_programs` switch was on, even if the
  `INTERNAL` marker was configured. Either now suffices. The same applies
  to internal system variables.

## 0.52.2

- **System variables and programs are complete again.** Entries whose CCU
  description carried no marker were dropped entirely instead of being
  imported and left switched off — so they could not be enabled in Home
  Assistant either. Everything is imported now; markers decide only what
  arrives switched on.
- **Calculated values keep their history after switching to this backend.**
  Their identifiers were missing a marker, so each one appeared a second
  time as an empty duplicate next to the entity holding your history. The
  duplicates (the ones ending in `_2`) become orphans and can be deleted.

## 0.52.1

- **The CCUs page opens again.** It stayed blank whenever the CCU reported
  its interface list, because the daemon read fields that firmware does
  not send — which also left every interface badge empty and marked every
  interface as unmanaged. All three are fixed.
- **Actuator channels can be pinned to favourites.** Until now only the
  device and its button channels could be pinned; switches, dimmers,
  blinds and thermostats could not. A pinned channel now shows its real
  control in the favourites view.

## 0.52.0

- **Charts show more than the last 30 days again.** Measurement history is
  kept for 13 months, but the charts only ever read the short-lived raw
  data, so anything older rendered empty. They now fall back to the hourly
  and daily summaries.
- **The sidebar shows how many messages are waiting** — service and alarm
  messages, updating live, so a pending message no longer has to be
  discovered by opening the list.
- **A start page per user.** Pick the view that opens after logging in
  (Settings → Interface). Follows you to another browser.
- **Electricity costs in the energy view.** Set a tariff under
  `persistence.history.energy_price_per_kwh` and consumption is shown with
  its cost. Without a tariff nothing changes.
- **Favourites became operable.** A pinned device now shows its live
  controls instead of a link; channels and programs can be pinned too.
- **The CCU's astro position is visible and editable** (Settings → System).
  Sunrise/sunset times for CCU programs and weekly profiles derive from it,
  so a wrong location silently shifted every astro schedule.
- **Shut down, safe mode and recovery for the CCU**, next to the existing
  reboot. Recovery is offered only where the firmware supports it.
- **Import a backup taken elsewhere.** A `.sbk` file can be uploaded and
  restored like a local backup; it is checked before it is stored, so the
  wrong file is refused immediately rather than mid-restore.
- **Optionally back up before a CCU firmware update.** The update starts
  only if the backup succeeded.
- Backups work again on an original CCU3, where the background backup
  helper does not exist.

## 0.51.0

- **Add-on updates are scriptable over WebSocket** (`addon_update.check`
  / `addon_update.install`) alongside REST and the Home Assistant
  update entity.

## 0.50.1

- **CCU add-on: self-update actually appears now.** Released add-on
  packages misidentified as standalone builds, hiding the new update
  card and the HA update entity. Install 0.50.1 once via the CCU WebUI;
  from then on updates run through the built-in mechanism.

## 0.50.0

- **The CCU add-on updates itself** (OpenCCU/RaspberryMatic): check and
  install add-on updates from the daemon's settings page, via the API,
  or straight from Home Assistant's update view — checksum-verified, no
  CCU reboot. (This affects the CCU add-on flavour; the HA add-on keeps
  updating through the add-on store as usual.)

## 0.49.3

- **Areas: group your rooms into floors or outbuildings.** Assign CCU
  rooms to operator-defined areas (e.g. ground floor, shed) in the rooms
  administration and filter the device list, overview, alarm pickers,
  and group editor by area.

## 0.49.2

- **Alarm wizard lists are searchable and filterable.** The outputs step
  has a search box now; sensor and output pickers filter by room and
  function, sort by name/room/model, and show the device model and rooms
  per row.
- **Alarm "areas" are now "zones".** The armable alarm unit is called a
  zone throughout the UI, API, and MQTT topics — the term "area" is
  freed up for the upcoming room grouping. Existing alarm configuration
  migrates automatically.
- **Sirens can now serve more than one alarm zone.** Enrolling a siren
  (or sensor) that another zone already uses no longer fails the save
  with an internal error — and a shared siren keeps sounding until the
  **last** alarming zone silences it, instead of going quiet when any
  single zone stops.


- **Alarm setup wizard actually works end to end.** Sensors and outputs are
  now selected directly inside the wizard (steps 2 and 3) instead of linking
  to tabs that need an area that does not exist yet; finishing creates the
  area and applies the selections in one go, and re-trying after an error no
  longer creates duplicate areas. Wizard progress survives navigating away.

## 0.49.0

- **Sysvar/program markers now control which entities Home Assistant enables
  by default.** With `sysvar_markers` / `program_markers` configured, only
  system variables and programs whose CCU description carries a marker arrive
  enabled; without markers they arrive disabled and you enable the ones you
  want in HA's entity registry. Entities HA already knows keep their current
  enabled/disabled state.

## 0.48.9

- **Custom-DP unique_ids are channel-level again**, matching aiohomematic's
  key shape — switching an HA entry between the direct-CCU and loom backends
  migrates custom entities (climate, switch, cover, lock, siren) instead of
  re-creating them.

## 0.48.8

- **Group editor shows members by name again.** After 0.48.7 a group's current
  members could show as bare addresses in the "edit group" dialog; they now show
  their device name, room and channel like the overview.

## 0.48.7

- **Heating groups no longer get stuck in the device inbox.** A heating
  group's virtual backing device could appear in the inbox and then refuse to
  be accepted; virtual devices are now kept out of the inbox entirely. Trying to
  accept an inbox entry the CCU no longer knows now reports a clear "not in
  inbox" (404) instead of a generic gateway error.
- **The heating-group overview shows member device names** (with room and
  channel) instead of bare addresses, and the group editor's "operate only via
  group" switch now explains what it does.

## 0.48.6

- **Security.** Completed the remote-proxy open-redirect hardening flagged by
  CodeQL; 0.48.5 covered the final write, this closes the remaining rewrite
  helpers. No user-visible change.

## 0.48.5

- **Security & maintenance.** Hardened the remote-proxy against open redirects
  (CodeQL) and refreshed bundled dependencies. No user-visible change.

## 0.48.4

- **Heating groups you create in the UI keep their members.** Saving a group
  with devices created it empty; groups are now saved with their members.
- **Live status stays connected through the remote-proxy.** When the UI was
  opened via the remote-proxy add-on (e.g. behind Traefik), the live connection
  still dropped in a loop; the daemon now accepts the token-authenticated live
  connection through the proxy chain.

## 0.48.3

- **Live status stays connected.** The UI's live connection dropped and
  reconnected about once a minute (a flickering indicator) because the browser
  never answered the server heartbeat; it now does and stays up. This also
  covers the chained-proxy case (Traefik in front of the remote-proxy add-on).
- **Group member picker shows config-pending devices.** Devices that still have
  a pending configuration are now listed greyed out with a "config pending"
  hint instead of silently disappearing.

## 0.48.2

- **Security fix.** Updated a bundled OpenAPI-validation library that could
  fail open (CRITICAL, GHSA-r277-6w6q-xmqw). No visible change; update
  recommended.

## 0.48.1

- **Live status no longer flickers behind a reverse proxy.** The UI's live
  connection (the "connected" indicator) dropped and reconnected in a loop
  when the add-on was reached through a proxy that rewrites the request host;
  the live WebSocket now accepts the proxy's forwarded host and stays
  connected.
- **Heating-group member picker redesigned.** Choosing members for a group now
  groups devices, adds a search box and room / only-selected filters, a
  select-whole-device checkbox, and a live list of what you have selected — so
  it stays usable even with hundreds of channels.

## 0.48.0

- **Manage heating groups from the UI.** The Heizungsgruppen view now lets you
  create, edit, and delete heating groups (pick a type, choose members, set the
  name and the "operate only via group" flag). Group changes are applied by the
  CCU itself (via its HMServer group endpoints), so the wiring stays exactly
  as the CCU computes it. Creating/editing also names the group's device and
  applies the operate-only flag to its members, and you can add a device to a
  group straight from the inbox when accepting it. Admin-only.
- **Central links now show whether they are active.** The central click-event
  panel (device detail → Direct links) reads the CCU state and marks each
  button channel active or inactive, with a device-wide active count — so you
  can see at a glance which channels forward their press events to the central.
  Reflects changes made in the CCU WebUI too.

## 0.47.4

- **Rooms & functions are now picked from a searchable dropdown** (device and
  channel detail + the inbox accept dialog) instead of a comma-separated text
  field — with a "+ create" option to add a brand-new room / function on the
  spot. Selections show as removable chips and save immediately.
- **Fixed: the diagram channel picker now works on iPad** — the channel and
  value dropdowns are native selects (iOS wheel picker) that register taps
  reliably.

## 0.47.3

- **Fixed umlauts in program condition/activity summaries** (rendered as `�`,
  e.g. `Sp�le`) — the device/channel names they list come from the ReGa layer
  as ISO-8859-1 and are now transcoded to UTF-8.
- **Guided diagram series editor**: pick device → channel → value from
  dropdowns instead of typing raw addresses; the value list shows only numeric
  data points with their unit.
- **Energy view is hidden when history recording is off** (like Diagrams).
- **"Edit on device"** from the direct-links overview opens the device's links
  tab; the **signal-quality list links the device**.

## 0.47.2

- **Heating groups now appear in the UI.** A real CCU returns a boolean group
  property that broke the group parser, so the Heizungsgruppen view came back
  empty; it now tolerates both the boolean and string form.
- **New: per-channel visibility & operation lock (G12).** Hide a channel from
  the operation surfaces (data-point list, MQTT, Matter) or lock it against
  control writes, per channel, from the device detail.
- **Basic/Bearer auth toggle now flags a required restart** in the config editor
  (it is wired at boot).

## 0.47.1

- **Fixed the brand logo not showing behind Ingress / the remote app.** The
  wordmark used a root-absolute path that bypassed the Ingress proxy prefix; it
  now renders both directly and behind the proxy.

## 0.47.0

- **Rooms and Gewerke can now be assigned per channel**, not just per
  device — the device detail gains an editor on each channel, matching
  how the CCU organises channels.
- **Teach in HmIP devices without internet access.** The inbox gains an
  offline teach-in form: enter a device's SGTIN and key from its label
  and only that device can pair — no keyserver/internet needed (API
  2.43.0).
- **Virtual remotes are now operable.** The CCU's virtual remote-control
  devices show a key grid with short/long press buttons; pressing a key
  behaves like a physical button press.
- **Restore a device's configuration after a factory reset.** A new
  device-detail action re-sends every stored channel setting and direct
  link to the device (HmIP-RF / BidCos-RF).
- **Replace a device with a new one.** From the inbox you can swap a
  broken or upgraded BidCos device for a new one — the CCU moves the
  links, teams and programs across and unpairs the old device.
- **Scan the wired bus for new devices.** The inbox gains a "Search wired
  bus" button for BidCos-Wired that finds newly connected wired devices
  and lists them for acceptance.
- **Test whether a device answers.** The device detail gains a "Test"
  action that sends a radio test frame and reports whether the device
  responds — the same check the CCU inbox offers.
- **Assign smoke detectors (and similar) to a team.** The device detail
  gains a per-channel team picker for BidCos-RF / HmIP-RF devices.

## 0.46.0

- **Heating groups are now listed (read-only).** OpenCCU-Loom can show the
  Homematic heating groups (HmIP / BidCos) configured on each CCU —
  their name, type, members, and the "operate only via group" flag —
  read straight from the CCU. Creating and editing groups will follow;
  this first step makes them visible (API 2.42.0).
- **New help hint on the press-event forwarding panel.** The device-detail
  Links tab now has an expandable note explaining why an HmIP button can
  seem to do nothing (without forwarding, many buttons never send their
  press events) and that turning forwarding on increases the device's
  radio duty cycle and battery use.
- **Toggling press-event forwarding now asks first and reports as a
  toast.** Enabling or disabling the central-link forwarding (whole device
  or a single channel) opens a confirmation dialog before it acts —
  disabling warns that CCU-side programs may use these press events and
  that afterwards neither CCU programs nor OpenCCU-Loom will receive them.
  The result appears as a toast instead of an inline banner.
- **Central-link toggle per channel.** The device-detail Links tab keeps
  the whole-device press-event forwarding switch and now adds a
  per-channel switch for each eligible channel, so you can route the
  clicks of a single button to OpenCCU-Loom without touching the rest of
  the device (API 2.36.0).
- **Turning a central link off now clears long-press forwarding too.**
  Deactivating the press-event forwarding for a channel now clears both
  the short-press and long-press usage counters on the device, matching
  the CCU WebUI's own behaviour — previously a long-press counter could
  linger and keep the device sending long-press events to the CCU after
  you switched the link off.
- **"Determine" button for channel settings.** Configuration parameters
  whose live value the device can report on demand now show a "Determine"
  button in the channel settings editor. Pressing it reads the current
  value straight from the device and drops it into the field as an
  unsaved edit you can still adjust or undo before saving. Mirrors the
  CCU WebUI's per-parameter "Determine" action.
- **Secured transmission (AES) per channel.** A device channel's
  configuration now shows a "Secured transmission" switch whenever the
  channel supports AES-signed telegrams. Turning it on asks first,
  reminding you that secured transmission increases the channel's radio
  load and — on battery devices — battery use; turning it off applies
  right away. This mirrors the CCU WebUI's transmit-mode dialog.
- **Firmware update warns on a busy radio, plus CCU firmware download.**
  When you trigger a device firmware update over a saturated radio
  interface (duty cycle 80 % or more), the confirm dialog now warns that
  the over-the-air transfer may stall — the update still runs, it is only
  a heads-up. The System page's CCU update card also gains an admin-only
  field to have a CCU download a firmware image from a URL onto the
  central so it is ready to install.
- **Radio load per interface on the Diagnostics page.** BidCos radio
  interfaces now show their transmit duty cycle and receive carrier
  sense right in the interface table — so a pure-BidCos setup or a
  radio-LAN gateway finally shows how close it is to its transmit budget,
  not just individual devices. The value updates every minute and is
  colour-coded (green, yellow from 60 %, red from 80 %). HmIP interfaces,
  where the CCU reports this per device instead, stay blank here.
- **Device admin from the UI.** Renaming a device now persists to the
  CCU (optionally renaming all channels along), single channels can be
  renamed, removing a device offers factory-reset / force options with
  a warning when direct links or programs still reference it, and
  accepting a new device from the inbox can set its name, rooms, and
  functions in one step.
- **Reboot a CCU from OpenCCU-Loom.** The Settings → System page gains a
  "CCU maintenance" card with a per-central reboot button (admin-only).
  Rebooting persists the CCU's state and restarts it; the connection drops
  briefly and recovers on its own. This restarts the CCU hardware, not the
  add-on (API 2.33.0).
- **Hide service messages permanently.** The Messages view's service
  messages gain a "Hide permanently" action that durably suppresses the
  message on the CCU (it stops being raised until you bring it back),
  plus a new "Suppressed" tab that lists the hidden messages with a
  "Restore" action. New `GET /service-messages/suppressed` and
  `POST /service-messages/unsuppress` REST endpoints and matching
  WebSocket commands back it; "Disable" now suppresses instead of just
  acknowledging (API 2.32.0).
- **"Acknowledge all" for messages.** The Messages view gains a per-tab
  "Acknowledge all" button that clears every quittable service message
  or every active alarm message in one CCU pass and reports how many
  were acknowledged. New `POST /service-messages/ack-all` and
  `POST /alarm-messages/ack-all` REST endpoints and the matching
  `*.ack_all` WebSocket commands back it (API 2.32.0).
- **Rename direct links.** The name and description of an existing
  direct link (Direktverknüpfung) can now be changed after creation —
  via the new pencil action in the device links view, the REST
  endpoint `PATCH /devices/{addr}/links`, or the `links.set_info`
  WebSocket command (API 2.35.0).
- **Motion-detector brightness helper in the link editor.** When a
  direct link's sender is a motion detector that reports a brightness
  reading, the LINK paramset editor now offers a one-click button on
  the brightness condition thresholds (`SHORT_COND_VALUE_LO`/`_HI` and
  the `LONG_` variants) that takes the sender's current brightness —
  no more reading the value off elsewhere and typing it in.
- **"Wird beim Aufwachen übertragen" hint for battery devices.** After
  adding or removing a direct link, or saving a LINK paramset, for a
  battery-powered device (rx mode `WAKEUP`/`LAZY_CONFIG`), the config UI
  now shows an info notice that the change is queued and only transfers
  the next time the device wakes up (e.g. on a button press) — instead
  of a plain "saved" confirmation. Mains devices keep the immediate
  confirmation.
- **Delete a program.** The program table gains a Delete action (guarded
  by a confirmation dialog) that removes a program from the CCU for good.
  REST/WS clients get the same via `DELETE /api/v1/programs/{id}` and the
  `programs.delete` command — both admin-only, since deletion is
  irreversible (API 2.34.0).
- **Run a program only when its condition is met.** The program table's
  execute-confirmation dialog gains an "Only run when the condition is
  met" toggle; the CCU then evaluates the program's condition and runs it
  only when satisfied, and the result toast tells you whether it actually
  executed. REST/WS clients get the same via an optional `check_conditions`
  flag on program execution, with an `executed` result (API 2.34.0).
- **Program list shows condition, activity and last execution.** The
  program table now renders a compact, language-neutral summary of each
  program's root rule — its trigger conditions and resulting activities
  (symbolic operators, CCU object names) — alongside a Last-executed
  column. REST clients get the same via new `condition_summary` and
  `activity_summary` fields on `GET /api/v1/programs` (API 2.34.0).
- **Show system programs on demand.** The program table gains a "Show
  system programs" toggle (off by default) that reveals CCU-internal
  programs (`Tmp_*`, `prgEnergyCounter_*`) without changing the config.
  REST/WS clients get the same via an optional `include_internal`
  parameter; without it the `include_internal_programs` setting still
  governs the default (API 2.34.0).
- **Assign a system variable to a device channel.** The system-variable
  create and edit dialogs now offer a searchable device/channel picker to
  set (or clear) a variable's channel assignment ("Kanalzuordnung"), just
  like the CCU's own WebUI. An unresolvable channel is rejected.
- **Create alarm system variables.** The system-variable create form
  now offers an ALARM type, provisioning a binary, acknowledgeable alarm
  line on the CCU (just like an alarm variable created in the CCU's own
  WebUI).
- **Rename system variables and describe them at creation.** The
  system-variable editor can now rename a variable, and the create form
  accepts a description up front (previously the name was fixed and the
  description could only be added afterwards).
- **List variables can be edited again.** The edit dialog now shows the
  value-list field for the CCU's real `LIST`-type variables (it
  previously only appeared for the create-time `ENUM` alias), so the
  options of an existing list variable can be changed.
- **Logic/alarm system variables toggle with a switch.** In the
  system-variable list and the favorites view, boolean sysvars of the
  CCU types `LOGIC` and `ALARM` (the most common kind) now render as an
  on/off switch instead of a free-text field, so they can be flipped
  with one click. Labelled list variables keep their dropdown.
- **System-variable state labels, visibility and logging.** A boolean
  variable's switch now shows the CCU state labels (e.g. "closed" /
  "open") instead of a bare toggle, and the edit and create dialogs let
  you set those two labels along with whether the variable is visible in
  the CCU WebUI and whether its value changes are logged to the
  measurement archive.

## 0.45.0

- **REST API: complete entity names for primary parameters.** The
  data-point summary's `translated_name` now also carries the
  channel-level collapsed name when the label is omitted, so REST
  clients never compose entity names themselves (API 2.29.0). MQTT
  discovery is unchanged.
- **REST API: custom data points ship their entity names.** The CDP
  summary gains `translated_name` and `parameter_name` — custom
  channel names, `ch<no>`/`vch<no>` group markers, and button-lock
  postfix labels are composed by the daemon.

## 0.44.3

- **Cleaner entity names for uniquely named channels.** The `ch<no>`
  postfix on data point names is now only appended when the channel
  name alone does not identify the channel (device-derived names,
  `<name>:<no>` scheme, or duplicate custom names). A channel with a
  unique custom name keeps its clean name — e.g. `Relay Status State`
  instead of `Relay Status State ch3`.

## 0.44.2

- Version ride-along with the OpenCCU-Loom Remote name-validation fix;
  no changes to this add-on.

## 0.44.1

- **New sibling add-on: OpenCCU-Loom Remote.** The store now also
  offers an ingress proxy that brings the Config UI of one or more
  **remote** OpenCCU-Loom instances into the HA sidebar — for setups
  where the daemon runs next to the CCU or at another site. This
  add-on itself is unchanged.

## 0.44.0

- **Changed: doorbells ring properly in Home Assistant.** Doorbell
  devices (HM-Sen-DB-PCB, HmIP-DBB, HmIP-DSD-PCB) now fire Home
  Assistant's standard `ring` event instead of a generic short press —
  required by HA from 2027.4 and used by its doorbell automations.
  **Note:** automations triggering on the `press_short` event type of
  these doorbell entities must be switched to `ring`.

## 0.43.4

- **Fixed: AI clients can actually switch devices now.** MCP write
  commands (set value, write paramset) failed with a central-ownership
  error for every real device channel; reads were unaffected.

## 0.43.3

- **Fixed: MCP access works now.** The MCP endpoint (for AI clients
  like Claude Desktop) rejected every login with 401 even with a valid
  API token. Also corrected the Claude Desktop configuration example
  in the documentation.

## 0.43.2

- **New: readable signal names.** Siren tone and light-pattern
  dropdowns (HmIP-ASIR) show translated names like "Frequenz
  steigend" instead of technical codes.
- **New: pick the optical signal on acoustic sirens.** The acoustic
  siren card now offers the optical pattern too — both are sent to
  the device together.
- **Fixed: "Saving failed … cannot back class".** Old alarm outputs
  created before channel validation could point at the wrong channel
  and silently block saving. Affected cards now show a clear warning
  and a one-click "repair channel" button.

## 0.43.1

- **New: alarm system variables without a device.** Adding a
  "system variable" alarm output now asks for the central and the
  variable — either a managed status variable (created automatically)
  or one of your existing alarm-type variables, which is set to true
  while the alarm is triggered. No more meaningless device picking,
  and the variable name is finally editable.
- **New: notification outputs really notify.** A "notification" alarm
  output now sends a dedicated event to MQTT, WebSocket, and webhook
  receivers when the area alarms — each channel can be switched on or
  off per output.
- **Improved: alarm keyfobs first.** The remote-key picker sorts
  security remotes (e.g. HmIP-KRCA) to the top and badges them.
- **Fixed: the remote-key picker actually finds your keys.** The
  candidate list was empty for every remote and wall button; keyfobs
  (HmIP-KRCA) and wall switches now appear.
- **Fixed: siren tone and light dropdowns.** HmIP-ASIR outputs offer
  their acoustic and optical signals as dropdowns (and the HmIP-MP3P
  its soundfiles) even for outputs enrolled with older versions.

## 0.43.0

- **New: smarter alarm output enrollment.** The "add output" dialog in
  the alarm settings now only offers devices that can actually perform
  the selected output class — sirens for the siren classes, actuators
  with device-side auto-off for plug-in sirens — with a real channel
  picker. Tone and light-pattern fields offer the device's own value
  lists (e.g. HmIP-ASIR), and MP3 players (HmIP-MP3P) get a soundfile
  picker for chirps. Saving rejects impossible device/class pairings
  immediately instead of failing later during an alarm.
- **New: arm your alarm with a keyfob remote.** Remote-key alarm codes
  (e.g. the Homematic IP keyfob remote HmIP-KRCA) can now be set up
  with a guided picker — choose the button, short or long press, the
  action (arm/disarm/silence/panic) and the area — instead of writing
  a JSON binding by hand.

## 0.42.9

- **Fixed: missing German/English labels on the HmIP-BWTH.** The
  cooling-mode comfort temperature and the wired-operation-mode
  setting showed their raw technical names in the device settings;
  both are now properly labelled.

## 0.42.8

- **Fixed: the firmware overview now notices updates.** Device firmware
  versions were read only once at start-up, so an update performed at
  the CCU never showed up — the overview kept offering "Update" for
  firmware that was installed long ago, and the "Reload" button did
  nothing. The add-on now re-checks firmware data every hour (faster
  while an update is running), and "Reload" fetches the current state
  from the CCU immediately. This also applies to the firmware update
  entities in Home Assistant.
- **Fixed: "Reload" on the system-variables page fetches from the CCU.**
  Previously it only re-read the add-on's own state, so a variable just
  changed at the CCU could stay stale for a few minutes; now the button
  pulls the current values from the CCU immediately. All other reload
  buttons and background refresh intervals were audited and verified.

## 0.42.7

- **Fixed: list-type system variables show their text again.** A CCU
  system variable with a value list (e.g. an alarm status with options
  like "Aus", "Vollschutz") published its numeric index instead of the
  option text, so Home Assistant rejected the value and the sensor
  stayed "unknown". The option text is published again.

## 0.42.6

- **Improved: alarm panels now tell clients when a code is needed.**
  The alarm-panel API reports per area whether arming or disarming
  requires an alarm code, so connected clients (e.g. the Home
  Assistant integration) can ask for the code upfront instead of
  failing after the fact. The API also advertises whether the alarm
  subsystem is available at all, so clients no longer have to guess.

## 0.42.5

- **New: devices paired at the CCU appear immediately.** A device you
  teach in while the add-on is running now shows up right away — in the
  UI, in MQTT/Home Assistant discovery, and as a Matter endpoint —
  including its CCU-assigned name and current values. Previously a new
  device only appeared after restarting the add-on. Devices deleted at
  the CCU now also disappear from the Matter bridge without a restart.

## 0.42.4

- **Fixed: the firmware overview no longer claims "up to date" for
  devices that have a pending update.** When the CCU knows a newer
  firmware but has not yet transferred it to the device, the overview
  now shows "Update available" with the hint "Awaiting transfer to the
  device", and such devices appear in the updates filter and counter.

## 0.42.3

- **Fixed: pairing mode ("install mode") never opened.** Starting the
  pairing window from the UI always failed with "Install mode write
  failed"; teaching in new devices works now, both per interface and
  targeted at a single device.
- **Fixed: the log viewer hid error reasons.** Failed operations showed
  an empty error object in the log viewer; the actual failure message
  is now visible, so problems can be diagnosed from the UI.

## 0.42.2

- **Fixed: saving direct-link settings from the channel editor.** The
  save always failed with "resource not found"; link configurations
  can be edited and saved again.
- **Fixed a whole class of "resource not found" errors.** IDs and
  names containing characters like `:`, `@`, spaces or umlauts
  (channel addresses, system variables, rooms, functions, programs)
  are now handled correctly on every API route.

## 0.42.1

- **Fixed: siren test fire from the UI.** The "Test fire" button on the
  alarm Outputs page returned "resource not found" for every output;
  testing sirens (including optical-only) works again.
- **Fixed: several alarm output settings did not reach the device.**
  The siren tone, chirp tones and dimmer level were saved under names
  the engine never read; they now work, and the chirp card offers the
  three real tone slots (arm, disarm, tick/chime). A misleading
  loud/silent toggle per output was removed — loud vs. silent is
  configured per mode on the Policies page.
- **New: sensor hold time and cross-zoning groups.** A sensor can
  require its activation to persist a few seconds before it counts, and
  sensors in the same group only alarm when two of them trip within 60
  seconds — both kill classic false-alarm sources. Panic sensors can
  now be marked as silent (duress) directly in the sensor editor.
- **Better guidance in the alarm UI.** Every alarm tab now starts with a
  short explanation, and the complex pages — especially Policies — explain
  every setting inline (code requirements, hazard/panic behaviour,
  pre-alarm, auto re-arm, schedules, sensor flags, output classes), in
  English and German.
- **New operator guide** for the alarm system in the documentation.

## 0.42.0

- **New: a complete, local alarm system.** OpenCCU-Loom now contains a
  native intrusion-alarm engine for your Homematic devices — no cloud,
  no extra hub. Create alarm areas, assign window/door contacts and
  motion detectors per protection mode (perimeter / full / night /
  vacation), pick sirens and lights as outputs, and control everything
  from the new "Alarm system" section in the UI, from Home Assistant
  (each area appears as an `alarm_control_panel` entity, plus a master
  panel), via REST/WebSocket, or from the command line.
- **Safety first**: sirens are always bounded — every activation has a
  finite duration and a per-incident sound budget, stops are verified
  and retried at the highest priority, and "silence sirens" works with
  one tap from every surface, never behind a confirmation dialog. A
  restarting add-on restores the armed state, running countdowns, and
  even a silenced alarm exactly as they were.
- **PIN codes, keypads, and remotes**: arm and disarm with per-person
  PIN codes (with permissions, guest validity windows, and an optional
  silent duress code), the HmIP-WKP keypad, or KRCA/KRC4 remotes.
- **Extras**: walk test with live checklist, filterable alarm journal
  with CSV export, arm schedules with reminders or opt-in auto-arm,
  pre-alarm stage, automatic re-arm after false alarms, door chime,
  and alarm events on the webhook plane for escalation automations.

## 0.41.0

- **Single sign-on (OIDC) maps your provider's roles correctly, and is
  hardened.** Roles from Keycloak (realm roles or groups) — or any OIDC provider
  — now map to OpenCCU-Loom's admin / operator / viewer through the `role_claim`
  setting; previously only a single hardcoded `role` claim worked, so most users
  ended up read-only. OIDC now also requires an https identity provider and
  validates the sign-in token more strictly. If you use OIDC, see the new
  Keycloak setup guide in the documentation.

## 0.40.0

- **Fixed: OpenCCU-Loom no longer uses up your CCU's login slots.** If you ever
  found yourself unable to log into the CCU's own web interface — with the CCU
  complaining about too many logged-in users — this was why. The add-on threw
  its CCU login away roughly every 90 seconds and logged in again without
  logging the old one out, so the abandoned logins piled up until the CCU ran
  out. Your CCU only allows a handful of logins at once (3 on stock firmware,
  10 on RaspberryMatic/OpenCCU) and that pool is shared with its web interface,
  so this could lock you out of your own CCU. OpenCCU-Loom now holds exactly
  one CCU login for as long as it runs, and hands it back when it no longer
  needs it. Backups and firmware downloads no longer consume an extra login
  either. **If you have been hitting this, no action is needed beyond updating
  — but a CCU reboot clears out any logins the old version left behind.**

- **The Home-Assistant look now covers the entire Config UI.** The HA visual
  skin introduced in 0.39.0 applied to the most-used screens; it now applies
  everywhere, and its default colors were refreshed to match current Home
  Assistant. The standalone OpenCCU-Loom look is unchanged.

## 0.39.0

- **You can now see when a CCU is still starting up.** Actions like enabling
  Matter coupling — or seeing the complete device list — only work once a CCU
  has finished loading. Until now an initializing CCU looked "offline" and its
  device list looked empty, with no hint why. Each CCU now shows an explicit
  status (Waiting for CCU / Initializing, with device-load progress / Ready);
  the device overview shows a "still loading" state instead of "no devices" and
  fills in automatically once loading finishes, and the Matter page explains
  when it is waiting for a CCU and becomes available as soon as at least one CCU
  is ready. With several CCUs each is tracked separately, so one still starting
  up never hides the others' devices or blocks Matter pairing.
- **The interface now matches Home Assistant.** Opened inside Home Assistant,
  the OpenCCU-Loom panel automatically adopts your active HA theme — colors and
  light/dark, including custom themes — so it no longer looks like a separate
  app. Opened on its own in a browser, you can choose the Home Assistant look or
  the default OpenCCU-Loom style under Settings → Appearance.

## 0.38.0

- **System-variable and hub entities now show a proper, translated name in Home
  Assistant.** Auto-generated CCU counter variables that used to appear under a
  raw name like `svEnergyCounter_14007_0001DBE9915BE4:6` now read e.g.
  "Energiezähler Gesamt" and are typed as energy sensors (with long-term
  statistics). All daemon-created entity names (system health, messages,
  install-mode, schedule, firmware, …) are now translated via the add-on's
  language setting; adding another language only needs a new translation file.
- **English users no longer see German entity names.** A few names (schedule
  channel switches, combined-timer sensor) were hardcoded German; they now
  follow the add-on's language setting.
- **The built-in /health and /about pages, the Matter device-card channel
  fallback, and the health/diagnostics notes** (client connected, breaker
  states, recovery) are now translated too.

## 0.37.0

- **CCU devices no longer hang under an "unknown device", and system variables
  reappear in Home Assistant.** On startup the CCU's serial number is read
  slightly after the devices load; a timing bug meant the hub layer (system
  variables, programs, the central "hub" device, service/alarm messages) was
  published before the serial was known and then never re-published — so every
  device showed a nameless "unknown device" as its parent and no system
  variables appeared. The hub layer is now (re-)published once the serial is
  available, so the central device is named and system variables — including
  the device they are assigned to — show up correctly.

## 0.36.0

- **System variables now appear under their device in Home Assistant.**
  Variables assigned to a channel in the CCU WebUI ("Kanalzuordnung") and
  variables whose name references a device (e.g. the CCU's automatic
  `svEnergyCounter_…` counters) are linked to that device instead of the
  hub — in MQTT discovery and through the REST/WS API.

## 0.35.0

Device-icon fixes and device-linked system variables.

- **Device icons now appear as an HA add-on**: the real CCU device pictures
  showed only a generic placeholder when the add-on ran under Home Assistant
  (they already worked on the CCU add-on) — they now load correctly through
  the Ingress proxy.
- **Device icons in dark mode**: the icons no longer sit in a glaring white
  box; the line-art is inverted to sit cleanly on the dark card.
- **"Login with OIDC" button works as an HA add-on**: the single sign-on
  button previously ran into a 404 under Home Assistant Ingress; it now
  reaches the login flow correctly.
- **System variables and programs on the right device**: a sysvar or program
  whose name references a device or channel now shows on that physical
  device's card instead of the central hub card.

## 0.34.0

Design & usability overhaul of the web UI.

- **Fresh look**: the UI now uses the Loom teal brand colour throughout,
  with a complete light/dark palette and a subtle woven signature on the
  login and loading screens.
- **Dark mode fixes**: no more white top bar, unreadable active menu
  entries or disabled buttons that look clickable.
- **Correct radio quality readings**: devices no longer show a bogus
  "RSSI 128 dBm" before their first radio event.
- **Clearer Matter page**: parameters are grouped per device, status icons
  come with a legend, and greyed-out checkboxes explain why.
- **Friendlier details**: destructive "Remove" is toned down, product
  photos render cleanly in dark mode, empty lists explain what will appear
  there, the connection badge explains itself, and the theme (light/dark/
  system) can now be set in Settings → Interface.

## 0.33.0

Matter interop hardening release.

- **Matter device numbering now survives restarts.** Endpoint numbers were
  silently re-allocated on every daemon start; fleet changes across a restart
  could break controller-side groups and automations.
- **Buttons behave like real Matter switches.** All press variants of a button
  now share one endpoint with correct press/long-press/release event sequences;
  held buttons no longer spam long-press events. Apple/Google re-learn button
  accessories once after this update.
- **Covers/blinds:** Apple Home now shows the correct direction arrow when a
  cover is moved from a wall button or CCU program; slider drags no longer send
  a burst of radio writes to duty-cycle-limited actuators; cover product types
  report correct values (visible after a controller re-sync).
- **Thermostats:** conformant SystemMode reporting — controllers syncing state
  back no longer get errors while a TRV runs its week program.
- **Faster reconnects:** controllers no longer show the bridge as unresponsive
  for minutes after a restart (graceful Matter session close on shutdown).
- **Dimmer transitions:** Matter transition times are now passed to the device
  as ramp time.
- New documentation on controller-ecosystem limits (Alexa needs UDP port 5540
  for pairing, ~80–100 devices per bridge, and more) in `docs/user/matter.md`.

## 0.32.0

- **Power/energy meters now update live in Matter.** A switch with a power meter
  (HmIP-BSM) now pushes its live power and energy readings to Apple/Google Home
  instead of only updating when the app reads them.
- **Matter button presses now work.** Subscribing to a button/action (via a
  Matter controller) previously failed; button-press events now reach the
  controller.

## 0.31.0

- **Irrigation valves now work in Matter.** An HmIP irrigation valve is now
  bridged as an on/off device, so you can switch it from Apple Home, Google
  Home or Alexa like any other switch.
- **Cleaner Matter device list.** The Matter exposure screen no longer lists
  internal service, status and overflow parameters (things you can never
  usefully expose) — only real, exposable data points appear.
- **New expert option `expose_secondary_channels`** (off by default). Turn it
  on if you want a multi-channel device's extra actor channels and its status
  channel to each appear as their own Matter endpoint.
- **Matter pairing no longer hangs after "Commissioning complete".** Adding the
  bridge to Apple/Google Home could spin a CPU core and abort with "could not
  add accessory"; pairing now completes cleanly.
- **Thermostat changes from Apple/Google now take effect.** Setting the target
  temperature or mode from a Matter controller reached the daemon but was
  rejected before it hit the CCU — it now applies.
- **Changes made elsewhere now reach Matter controllers.** Turning a light,
  thermostat, cover, lock or siren on/off at the wall or via a CCU program now
  updates the accessory in Apple/Google Home instead of only reflecting
  commands the app itself sent.

## 0.30.0

- **Thermostat away mode now takes effect.** Setting an away/holiday period on an
  HmIP thermostat previously sent the wrong values, so the away temperature and
  end time were ignored by the CCU. It now sends the correct parameters and the
  away setpoint and end time work as expected.
- **Clearer errors when a value is rejected.** Writing an invalid value to a data
  point (e.g. a read-only parameter or a value outside the allowed range) now
  returns a "bad request" instead of misreporting it as a temporary CCU outage.
- **Timed durations shown in the editor match what was set.** The value picked
  for on-time / ramp durations now matches the reference implementation, so the
  editor shows the same value the device stores.
- Under the hood: a large batch of test and CI hardening across the device model
  and the MQTT, REST, WebSocket, SPA, and Matter surfaces — no functional change
  for you, but future regressions in those areas are now caught automatically.

## 0.29.0

- **HmIP-LSC colour lamps now offer a warm/cold white (colour temperature)
  control.** The HmIP-LSC supports both full colour and colour temperature at
  the same time; it was previously shown as a plain colour light, so the white
  slider never appeared. It now exposes both, and Home Assistant shows whichever
  is currently active.
- **Doorbell buttons are recognised as doorbells.** The ring of an HmIP-DBB or
  HmIP-DSD-PCB is now published as a doorbell event instead of a generic button
  press, so it appears with the right icon and can trigger doorbell automations.

## 0.28.2

- **Fixed the device control tiles in the Config UI.** Several buttons and
  sliders were sending the wrong command under the hood, so they either did
  nothing (with an error) or did the wrong thing: the switch "on for" button,
  the valve's timed-open preset (which opened for a fraction of a second
  instead of minutes), the light brightness slider, the fixed-colour and
  effect pickers, colour saturation, and the thermostat's "away for a while"
  action. All of these now work as expected. The switch and valve timed
  actions also gained a proper duration input with quick presets instead of a
  single fixed button.

## 0.28.1

- **Fixed a start-up hiccup with the CCU connection.** When the daemon
  started (or a CCU session expired), several requests could each open
  their own CCU login at the same moment and trip the CCU's session
  limit, leaving devices briefly unavailable. The daemon now shares a
  single login instead of racing, so start-up is reliable.
- **Hardened the CCU callback listeners against LAN abuse.** The two
  ports the daemon opens for the CCU to push events to (XML-RPC and
  BIN-RPC) now limit how many connections a single host can hold open at
  once, so another device on your network can no longer exhaust the
  daemon's memory by flooding them. A new expert option lets you restrict
  those ports to accept callbacks only from your configured CCUs. No
  action is needed — the defaults keep working as before.

## 0.28.0

- **CCU disable/edit in the Config UI now actually takes effect
  immediately.** Disabling a connected CCU now really disconnects it
  right away, and an edit that can't be applied live now tells you a
  restart is required instead of showing a plain "saved" message.
- **MQTT reliability fixes.** Command and Home Assistant birth-sync
  handling no longer risk stalling the MQTT connection under load, and
  removing a device now also clears its retained MQTT state so it
  doesn't linger as "available" forever.
- **Backup and restore are now correct with multiple CCUs.** Backups
  and restores are matched to the right CCU instead of always using
  the first one; the Backups page lets you pick which CCU to back up
  when more than one is configured.
- **Config UI polish.** Program and system-variable lists no longer
  silently stop after the first page of results; Settings and the
  confirmation dialog used for delete/disable actions now behave
  consistently with the rest of the app (toast messages, keyboard
  focus handling).
- **New Diagnostics panel** showing per-CCU connection reliability
  status and values-cache statistics, with a reset action.
- **Backup documentation corrected**: the exported archive does not
  include your encryption key — the guidance now says so clearly, and
  `backup create` prints a reminder after every run.
- Various smaller reliability, metrics-accuracy, and internal
  test-coverage improvements; see the full changelog for details.

## 0.27.2

- **New "About" page in the web interface.** The sidebar now shows the
  daemon version at the bottom; clicking it (or the new About entry)
  opens a page with everything a support question needs: version,
  build details, uptime, your CCUs with their firmware versions and
  pending CCU updates, and the license and project links.

## 0.27.1

- **Maintenance release for the CCU/RaspberryMatic add-on variant.**
  Installing or updating that add-on no longer restarts the CCU on
  RaspberryMatic / OpenCCU. No functional changes for the Home
  Assistant add-on — this release only keeps its version in step.

## 0.27.0

- **Security and reliability hardening.** This release rolls up the
  fixes collected since 0.26.6: idempotent REST requests can no longer
  leak one user's response to another, request bodies are size-capped
  to prevent memory exhaustion, the OIDC login flow is hardened against
  token replay, and server errors no longer echo internal details.
- **Maintenance.** Refreshed the underlying software libraries and the
  web-interface toolchain to their latest compatible versions. No
  changes to how you use the add-on.

## 0.26.6

- **Matter pairing: fixes "device not found" in networks with an mDNS
  repeater (multiple subnets/VLANs).** The bridge's answer to the
  phone's device search used a packet format that strict network
  equipment silently discards, so the search reply never reached the
  phone. The answer now follows the mDNS standard exactly and passes
  through repeaters. Together with the 0.26.5 fix, both discovery
  paths (proactive announcement and live query) now work.

## 0.26.5

- **Matter pairing: phones now actually find the bridge.** Apple/Google
  phones search for a Matter device using a filter derived from the QR
  code. The bridge answered general discovery but never proactively
  announced the filter entry the phone looks for, so pairing kept
  failing with "device not found" even after the 0.26.4 fixes. The
  bridge now announces the filter records when the pairing window
  opens and retracts them when it closes.

## 0.26.4

- **Matter pairing works out of the box now.** The bridge previously
  did NOT announce itself on the network unless the expert setting
  `north.matter.mdns_advertise: zeroconf` was set manually — phones and
  hubs reported "device not found" after scanning the QR code. The
  bridge now advertises by default when Matter is enabled.
- **Correct pairing code with default settings.** With no discriminator
  configured, the QR / manual pairing code and the network announcement
  used a wrong placeholder value; they now use the documented default
  consistently.
- **More reliable pairing on the add-on.** The Matter network
  announcement no longer includes internal container addresses
  (Docker / Supervisor networks), which could stall pairing while the
  phone tried unreachable addresses.

## 0.26.3

- **CCU address is validated on save.** The configured CCU host must be
  a plain hostname or IP address; values containing a scheme, path, or
  an embedded port are rejected with a clear message instead of causing
  confusing connection errors later. Existing valid configurations are
  unaffected.

## 0.26.2

- **Setting system variables works again for all types.** Writes to
  list/enum (e.g. `Aus;Niedrig;Normal;Hoch`), number, integer, and
  boolean system variables were silently dropped — the UI/MQTT reported
  success but the CCU value never changed; only text variables worked.
  All types now write correctly, values are converted to the variable's
  declared type (labels, `on/off`, numeric strings all accepted), and
  invalid values are rejected with a clear error instead of vanishing.

## 0.26.1

- **CCU writes no longer break after a CCU reboot or idle session.**
  When the CCU dropped the login session (reboot, ReGa restart,
  inactivity), setting system variables or running programs failed
  permanently with `access denied ("ADMIN" needed 0)` until the add-on
  was restarted. The bridge now keeps the CCU session alive and
  automatically logs in again when the CCU rejects a stale session.
- **Matter: new pairings work again (broken since 0.23.0).** A
  deadlock in the commissioning handshake made every NEW pairing time
  out (Apple Home / Google Home / Home Assistant alike);
  already-paired setups were unaffected. If pairing failed for you,
  retry after this update.
- Internal: chip-tool commissioning suite now runs in CI; from-source
  Docker build repaired.

## 0.26.0

- **MQTT 5.0 by default + circuit breaker.** The MQTT transport was
  upgraded (shared go-mqtt v1.1.0): the bridge speaks MQTT 5.0 on the
  wire — if your broker only supports 3.1.1 (e.g. very old Mosquitto),
  set the new expert option `north.mqtt.protocol_version: "3.1.1"`;
  the connect error names this fix explicitly. Publishes are now
  protected by a circuit breaker: a degraded broker (link up, acks
  missing) no longer stalls the publish pipeline on ack timeouts, and
  breaker trips are visible in the diagnostics counters.
- **Faster, more resilient restarts.** Device and paramset
  descriptions are now persisted across restarts (fleet-wide after one
  boot against a reachable CCU) and the "clear caches + re-pull" admin
  action also clears these persisted rows.
- **Config options now tell the truth.** `basic_enabled` /
  `bearer_enabled` actually gate their auth schemes (default on; an
  explicit `false` rejects the scheme even with credentials
  configured); the never-evaluated `session_enabled` option was
  removed — session login is always available. The
  `ccu_data.easymode_path` override is honored.
- **Diagnostics that were silently empty now work**: the metrics
  snapshot's model section (device/channel/data-point/program counts),
  circuit-breaker/ping-pong/retry incidents, and the reliability event
  stream.
- Internal: large dead-code cleanup (~7,500 lines of unwired
  duplicates removed) guarded by a new CI ratchet; repaired
  integration test suites and their CI gate.

## 0.25.0

- **Security & robustness hardening across the whole northbound surface.** A
  deep code-vs-code audit closed a wave of issues: WebSocket write commands now
  enforce the same roles as REST, the audit trail and CCU passwords are no
  longer exposed to non-admin users, API tokens can be given an expiry, OIDC
  login-CSRF is closed, and session cookies are marked Secure behind TLS.
- **Matter pairing now works reliably.** The bridge reassembles its topology
  automatically once the CCU devices finish loading, so commissioning succeeds
  after a restart without having to toggle a device exposure first. MASTER
  configuration writes are enforced against the edit lock server-side.
- **Backups are encrypted at rest.** Archives are sealed with the data-dir key
  (mode 0600), so a stolen backup no longer leaks live session tokens or
  credentials; restore is atomic and rejects path-traversal entries. Note:
  restoring onto a fresh host needs the `OPENCCU_LOOM_SECRET_KEY` (or `secret.key`
  copied out of band).
- **Correct energy & history figures.** The measurement rollup was rebuilt so
  “energy today” is populated and totals no longer under-count, and retention no
  longer corrupts finalized buckets.
- **Steadier CCU communication.** A duty-cycle stall no longer blocks unrelated
  reads, reconnects are staggered, and a slow MQTT broker no longer freezes
  event delivery.
- Plus `hmcli` and config-pipeline hardening and many smaller fixes — see the
  project CHANGELOG for the full list.

## 0.24.0

- **More Matter parity and hardening.** A second, independent code-vs-code
  re-audit against the reference stack closed a further wave of gaps:
  - Access control is now enforced on Matter *event* reads and subscriptions
    too, so one ecosystem can no longer see another's access-control activity;
    writes to read-only attributes (like a light's on/off state field) are
    rejected instead of quietly reaching the device.
  - Commissioning is sturdier — repeated wrong pass-codes now count against the
    pairing-attempt limit, and controllers that present a longer certificate
    serial (seen on some TVs) can pair.
  - Editing which devices are exposed no longer makes every controller
    re-download the whole bridge.
  - Door locks require a fresh "timed" request to lock/unlock; heating-only
    thermostats stop showing a cooling control; blinds, colour lights and
    on/off switches report a few status fields more faithfully.
- The Matter bridge remains **opt-in and off by default** (`north.matter.enabled`).

## 0.23.1

- **More stable MQTT connection.** The MQTT client no longer tears down and
  reconnects on a brief network hiccup or a busy moment — it now tolerates a
  single missed keep-alive before declaring the link dead, so you'll see far
  fewer spurious disconnect/reconnect log lines against a healthy broker.
- Internally, the MQTT transport moved to the shared `go-mqtt` library; the
  add-on's MQTT behaviour is otherwise unchanged.

## 0.23.0

- **Matter bridge hardening.** A wave of correctness and security fixes brings
  the Matter side closer to the reference stack:
  - Commissioning is more robust — re-pairing after an interrupted attempt, and
    "add to another ecosystem" flows, recover cleanly; only one pairing runs at
    a time; and a re-connecting controller's fast-resume no longer lands on a
    dead session.
  - Certificate updates (UpdateNOC) are now validated before they are stored,
    duplicate fabrics and mismatched keys are rejected, and a removed fabric's
    stale discovery record is withdrawn instead of lingering.
  - Access-control is enforced on every subscription report and per attribute /
    command, closing a privilege-escalation and a cross-ecosystem data-leak
    path; device-type-scoped access rules are honoured.
  - Bridged devices report a stable data-version, so controllers stop
    re-downloading the whole bridge on every reconnect; the human-set bridge
    name/location and event history survive a restart; and the periodic mDNS
    re-announce no longer churns Apple's device cache.
- The Matter bridge remains **opt-in and off by default** (`north.matter.enabled`).

## 0.22.0

- **New Energy view** (`#/energy`) — per-device power/energy consumption and
  feed-in, backed by new persistent hourly/daily history rollup tiers with
  configurable retention.
- **Add or remove a CCU without restarting the add-on.** Adopting or dropping
  a CCU from the Config UI now takes effect immediately.
- **New cross-CCU Fleet view** (`#/fleet`) — see every configured CCU, its
  online status, interfaces and device count at a glance.
- **New whole-home Overview** (`#/overview`) — every device's tile in one
  grouped, filterable dashboard.
- **New Access Control view** (`#/access`) — manage Basic-auth users and API
  tokens from the browser instead of editing the config file.
- **`hmcli` admin CLI** gained `devices`, `sysvar`, `program`, `paramset` and
  `events tail` command groups for scripting against a running daemon.
- **Scheduled, automatic CCU backups** with per-CCU retention (`backup:`
  config section, off by default).
- **Inbound and outbound webhooks** — trigger a value/program change via a
  webhook call, and/or have the add-on POST signed events to your own
  endpoint (both opt-in, off by default).
- **Matter bridge**: commissioning-window commands now correctly require a
  timed interaction window, matching Matter's conformance rules.

## 0.21.3

- **All ports are now configurable in the add-on options.** Set `rest_port`
  (default 8119, the Config UI / Ingress port), `xmlrpc_callback_port` (8120)
  and `binrpc_callback_port` (8129) directly — handy to avoid clashes with other
  things on your Home Assistant host. The previous fixed port list (which did
  nothing under host networking) was removed.
- **The default UI port changed from 8080 to 8119.** Direct access is now at
  `http://<ha-host>:8119/app/`. The sidebar panel keeps working unchanged; only
  change `rest_port` if you access the UI directly (then it stays at 8119 for
  the panel).

## 0.21.2

- **A CCU you run on the same machine (configured as `localhost`) is no longer
  shown again as a new discovery.** Once such a CCU connects, OpenCCU-Loom learns
  its serial automatically and recognises it as already configured — no matter
  which address you used. Also fixes CCUs that were added before this recognition
  existed; they are picked up after they next connect.

## 0.21.1

- **More reliable recognition of already-added CCUs.** A found CCU is now matched
  by its short 10-character serial — the same form the CCU reports internally — so
  it is recognised as "already configured" consistently, even across address
  changes. CCUs added in 0.21.0 keep being recognised.

## 0.21.0

- **Found CCUs are recognised even after their address changes.** Discovery now
  remembers a CCU by its hardware serial, so a CCU whose IP changed isn't shown
  again as "new". CCUs added before this update keep working and are matched by
  address until you re-add them.
- **Adding a found CCU pre-fills a stable address.** If the CCU runs on the same
  machine as OpenCCU-Loom it is filled in as `localhost`; if it runs as another
  Home Assistant add-on, its add-on hostname is used instead of the changing
  docker IP — so the connection keeps working across restarts.

## 0.20.1

- **Opening the add-on no longer gets stuck on the setup wizard.** When you open
  OpenCCU-Loom through the Home Assistant sidebar you are already signed in as
  admin, so it now takes you straight into the app instead of showing the
  first-time setup screen (which couldn't be finished and ended on a login page
  you have no password for). Add or change your CCU and MQTT settings any time
  under Settings → CCUs.
- **Brief "session expired" hiccups now recover on their own** instead of
  bouncing you to a login screen.

## 0.20.0

- **CCUs on your network are now found automatically.** OpenCCU-Loom scans the
  local network for Homematic / OpenCCU central units and shows them in
  Settings → CCUs and during first-time setup, so you can add a CCU with its
  address already filled in instead of typing it. CCUs you don't want can be
  ignored (they stay hidden until you un-ignore them).
- This only listens on the local network; nothing about the add-on is sent
  out, and it simply finds nothing if your network blocks discovery. You can
  turn it off under `north.discovery.ssdp`.

## 0.19.0

- **First-run setup and login now run entirely in the web UI.** The initial
  setup wizard (admin account → language → CCU → MQTT) is now part of the
  single-page app instead of a separate no-JS page, so onboarding looks and
  behaves like the rest of the panel. Nothing changes for existing
  installations — you sign in exactly as before.
- The `/health` and `/about` pages stay available as a plain fallback for the
  rare case where the web UI itself fails to load.
- Login attempts keep their per-address brute-force speed-bump.

## 0.18.5

- **Fixed: setting colour or colour-temperature on a Matter light now works.**
  Colour-picker changes from Apple Home / Google Home were silently dropped (the
  bulb never changed); the ColorControl command path is now decoded correctly.
- Health view now shows a `scheduler` row that flags when a background job has
  recently failed (and clears once things settle).
- "Reload device" now refetches only that device and its channels instead of
  every device on the CCU — faster on large installations.
- Internal: filled in the OpenAPI schema for several REST responses so the
  documented API and the web UI stay in sync, and removed unused code. No
  functional change from these two.

## 0.18.0

- **Combined data points** for cover blinds (level + slats) and RGB lights (hue
  + saturation) are now published as their own MQTT / Home Assistant entities.
- **Service & alarm messages now show a readable name** (the translated message
  code, e.g. "Low Battery") instead of only the raw identifier.
- Removed an unused, speculative HmIP-COOK ("hood") device type that had no real
  HomeMatic counterpart.

## 0.17.5

- **Fixed: Matter string attribute writes (e.g. device name) are no longer
  stored as empty.** Plus a conformance sweep against matter.js HEAD (TLV
  string handling, Read/Subscribe path validation, write DataVersion/status
  rules, event-path urgency, VendorID validation).
- The embedded Matter schema snapshot now records the exact matter.js commit it
  was generated from.

## 0.17.4

- **Fixed: the device-detail header now uses the full width on narrow screens.**
  Inside the Home Assistant sidebar (Ingress), the device page header squeezed
  the device name and model into a sliver and wrapped them character-by-character;
  it now stacks cleanly and only places the action buttons beside the title when
  there is enough room.

## 0.17.3

- **Updated the embedded Homematic metadata to openccu-data 2026.6.1** (device
  translations + easymode definitions), including curated labels for HmIP-DLP,
  HmIP-UDI-SMI55, HmIP-SMO230 and HmIP-SWDO-PL-2.

## 0.17.2

- **Fixed: removed devices now disappear from Home Assistant immediately.** A
  device deleted from the CCU while the daemon runs has its HA-Discovery configs
  retracted right away, instead of lingering as "unavailable" until the next
  daemon restart.

## 0.17.1

- **Fixed: battery values now show in the Signal-quality table.** Battery level
  is read from the calculated voltage level (which was previously missed), and
  low-battery now also recognises HmIP's `LOWBAT` flag.
- **Every sensible table column is now sortable** by clicking its header,
  across all tables in the Config UI.

## 0.17.0

- **Homogeneous, sortable tables across the Config UI.** Devices, system
  variables, programs, firmware, the new Signal-quality view, plus messages,
  inbox, backups, the audit log, Matter, and the settings admin tables now
  share one table with click-to-sort columns, search, and remembered settings.
- **Signal quality** is its own menu entry: per-device RSSI (colour-coded),
  battery level (colour-coded), and reachability — searchable and sortable.
- **Device list** gains a cards ↔ table toggle (multi-select and grouping
  kept), and remembers your view, search, sort, and filters across reloads.

## 0.16.1

- **RSSI overview now works for HmIP devices.** The new "Signal quality (RSSI)"
  section on the Diagnostics page shows per-device reception strength
  (RSSI_DEVICE / RSSI_PEER, dBm) plus reachability for HmIP and BidCos devices
  alike — replacing the 0.16.0 approach that only worked for classic BidCos-RF
  and showed "no data" on HmIP.

## 0.16.0

- **RF reception matrix.** The CCU's pairwise device ↔ partner RSSI matrix is
  now available for RF diagnostics — as a new on-demand "Signal / RSSI matrix"
  section on the Diagnostics page, plus a REST endpoint and WebSocket command —
  alongside the existing per-device signal-quality view.
- **Regex search in the config UI lists.** The device, system-variable, and
  program lists now accept regular expressions (e.g. `BidCos-RF\.MEQ`,
  `MEQ|HEQ`) and fall back to a plain substring match otherwise.
- **Favorites are now a quick-control surface.** Pinned system variables can be
  changed inline (toggle / number / select) right on the start page, and
  inactive programs are dimmed in the program list for easier scanning.
- Removed the obsolete `north.ui.listen` setting — the bootstrap UI has shared
  the same listener (and HA Ingress port) since 0.14.0, so it had no effect. No
  action needed unless you set it by hand; if so, just delete the key.

## 0.15.0

- **`GET /incidents` now returns the recorded incidents** — the diagnostics
  panel was always showing an empty list even though incidents were being
  persisted; this is now fixed.
- **REST API bumped to 2.1.0** (additive) — seven response schemas corrected
  to match what the server actually sends; generated client types regenerated.
- **Optional Matter TimeSynchronization cluster** — new
  `north.matter.enable_time_sync` flag (default off) for controllers that
  require a time-sync surface; leave it off unless your controller needs it.
- Manual device reload now also refreshes link-peer addresses.

## 0.14.6

- **CLI tools (`hmcli`)** now correctly honour `OPENCCU_LOOM_DATA_DIR` when
  run without `--config`, so a containerised `hmcli backup` or
  `hmcli config` opens the same `/data` store the daemon uses.

## 0.14.5

- **CRITICAL — configuration and database were lost on every restart /
  add-on update.** When the daemon started without a config file (the
  normal add-on case), it ignored `OPENCCU_LOOM_DATA_DIR` and wrote its
  SQLite database to an ephemeral path inside the container — so every
  restart started with an empty database, losing your CCU connections,
  admin user, and all SPA-edited settings. **After updating to 0.14.5,
  re-create your CCU and admin user once; from that point on they survive
  restarts and add-on updates.**

## 0.14.4

- **mDNS no longer advertises container-internal addresses.** The add-on's
  mDNS advertisement previously included Docker bridge IPs (e.g.
  `172.30.232.1`); `homematicip_local` would resolve the daemon to that
  address and fail to connect. Only routable LAN addresses are now published.
- Config fields for `public_url`, `tls_cert_file`, and `tls_key_file` now
  have proper labels and help text in the SPA (EN + DE).

## 0.14.3

- **HA Ingress auth passthrough is now ON by default in the add-on.**
  Opening OpenCCU-Loom through the Home Assistant sidebar now logs you
  straight in as admin — no login page, no setup redirect. This relies on
  `panel_admin: true` restricting Ingress to HA admins. Set
  `north.rest.auth.ha_ingress.enabled: false` to opt out and use the
  CCU / local login instead.

## 0.14.2

- **Onboarding (first-run setup wizard) now works behind HA Ingress.**
  Form POSTs and redirects in the setup wizard were resolving against the HA
  origin instead of the add-on's Ingress path, so the wizard could not be
  submitted. All server-rendered pages now emit Ingress-prefix-aware URLs.

## 0.14.1

- **First-run redirect no longer traps CCU-login users on `/setup`.**
  After updating to 0.14.0, operators using CCU-delegated login (the default
  in the add-on) were redirected to the "Create administrator account" wizard.
  The redirect now fires only when there is genuinely no way to authenticate
  (no local user, no CCU auth, no OIDC).
- Setup wizard step indicator now shows the correct "Step N of M" text.

## 0.14.0

- **Single-port onboarding** — login, first-run setup, and OIDC callback are
  now served on the same port as the REST/SPA listener (`:8080`). The
  separate `:8081` port is gone; the add-on no longer exposes it. If you
  referenced port 8081 anywhere, switch to 8080.
- **CCU-delegated login** (ADR 0043) — operators can now log in with their
  CCU username and password; the CCU is only contacted at login, the
  resulting session carries full access. Configured via
  `north.rest.auth.ccu`; CCU-primary is the default in the add-on (local
  users act as break-glass fallback).
- **HA Ingress auth passthrough** (opt-in, default off in this release —
  enabled by default from 0.14.3) — a request proxied through the HA
  Supervisor is accepted as an authenticated admin without a local login.

## 0.13.3

- **HA add-on image now publishes correctly.** The 0.13.0–0.13.2 releases
  failed to publish the HA add-on image due to CI tooling issues. 0.13.3
  switches to a reliable `docker/build-push-action` build. If you were on an
  earlier 0.13.x version and the add-on image was missing, update to 0.13.3.

## 0.13.2

- Attempted fix for HA add-on image publish (superseded by 0.13.3). Daemon
  binaries and the CCU/RaspberryMatic add-on were unaffected in all 0.13.x
  releases.

## 0.13.1

- Attempted fix for HA add-on image publish (superseded by 0.13.2).

## 0.13.0

- **"CCU login" tab in Settings now saves correctly.** The CCU-auth section
  was wired in the SPA but not registered in the backend, so saves were
  rejected with a 400 error.
- **Tri-state config toggles** (e.g. `ccu.primary`) now preserve the "unset /
  use default" state instead of silently writing `false`.
- **Device teach-in (install mode) now works.** Starting pairing from the
  SPA inbox no longer returns a 502. Per-interface install-mode is now wired
  for HmIP-RF, BidCos-RF, and BidCos-Wired; the inbox lists the available
  radios.
- The deprecated CCU-wide `GET`/`POST /install-mode` endpoints are removed;
  use `GET`/`POST /install-mode/interfaces`. API version bumped to 2.0.0.

## 0.12.0

- **CCU as an authentication provider** (ADR 0043, editable in SPA → Settings
  → "CCU login"). Log in with your CCU username and password; CCU-primary is
  the default in the add-on.
- **Rooms & functions management** in Settings → Groups (create / rename /
  delete), Favorites / start page, self-service password change, log-level
  override, audit export with CSV download, and targeted teach-in (serial
  pairing + interface selection).
- **HTTPS** for the daemon listener — set `north.rest.tls_cert_file` +
  `tls_key_file`; certificate hot-reloads without a restart.
- Six additional CCU WebUI parity gaps closed in the SPA (direct-link sender
  side, runtime log-level override, audit date-range filter + pagination).

## 0.11.3

- **HmIP-FWI fingerprint reader fix** — `CODE_ID=31` (idle/standby) was
  being dropped, keeping the last recognized code instead of clearing it.
  The paramset cache is rebuilt on first boot after this update.

## 0.11.2

- **Optimistic values now roll back immediately** when a CCU write is
  rejected (previously they lingered for the full 30 s timeout, making
  switches appear stuck).

## 0.11.1

- **Virtual heating-group temperatures no longer report a spurious `0`**
  after a CCU restart.

## 0.11.0

- Firmware-refresh WebSocket command is now wired.
- `unique_id` is now present on week-profile and schedule-channel-switch
  entities in the REST API.

## 0.10.1

- **ReGa bulk seeder fix** — the seeder no longer drops legitimate `0`
  readings (e.g. `ACTUAL_TEMPERATURE=0 °C`) while still suppressing
  post-restart placeholders. Fixes spurious `0` values reported after a CCU
  restart for all device types.

## 0.10.0

- `unique_id` is now guaranteed non-empty on all REST/WS entity summaries.
- New `update_status` field on device summaries (`up_to_date |
  update_available | installing`).
- Hub pseudo-addresses and climate vocabulary exported as named constants in
  the API schema.

## 0.9.1

- Corrects the published OpenAPI spec for the 0.9.0 wire additions (D1–D3);
  generated client type packages were missing these schemas.

## 0.9.0

- **`hub.<central>.system_update` WebSocket push** — no more polling for
  firmware update state.
- `value_translations` on data-point summaries for ENUM parameters (localized
  labels in the request locale).
- `functions` (Gewerke) now on channel summaries as well as device summaries.
- **Breaking change for `set_color` callers:** light saturation is now
  `0..100` throughout (was `0..1` on some device types); update any client
  that sent saturation as a fraction.

## 0.8.0

- Hub singletons now accessible at `GET /api/v1/hub/data-points` (alarm,
  service messages, inbox, firmware, metrics, connectivity, install-mode).
- Per-device event groups at `GET …/channels/{no}/event-groups`.
- New WebSocket broadcasts for hub singletons eliminate the 30 s hub-refresh
  poll loop.
- Text-display option lists (colors, alignments, etc.) now included in CDP
  state.

## 0.7.1

- Device and channel config reload now available via REST (`POST
  /api/v1/devices/{addr}/reload`, `POST …/channels/{channel}/reload`) in
  addition to the existing WebSocket commands.

## 0.7.0

- **Device-action services** (parity with the HA integration's service
  surface): climate away-mode, on-time for lights/switches/valves, cover
  combined position+tilt, siren turn-on/stop, text-display send/clear.
- Session recording, schedule copy, and force sysvar-refresh commands added.

## 0.6.0

- **Login sessions now survive a daemon restart** — a restart no longer logs
  everyone out.
- **Reverse-proxy support** — set `north.rest.public_url` so the CCU add-on
  "Open Config UI" button links to the correct public address behind a TLS
  proxy.
- **Device-definition export** — `GET /devices/{addr}/export-definition` and
  `hmcli export-def` produce a pydevccu / godevccu-compatible fixture zip.
- **Devices now always appear with their names** — the daemon waits for the
  CCU's readiness endpoint before loading devices, so a co-booting CCU never
  yields nameless devices.
- Config-save behaviour made homogeneous: saving any section now persists to
  the DB and shows the restart-pending banner rather than firing an immediate
  restart. Secrets in section editors are now masked.
- Dark-mode, accessibility, and UX consistency improvements across the SPA.

## 0.5.1

- **Two daemons against the same CCU no longer drag each other's `/health`
  to 503** (ping/pong caller-id scoping).
- **Sensors no longer report spurious `0` after a CCU restart** — the ReGa
  bulk seeder now skips empty/not-yet-measured values.
- `available` for REST/WS/MQTT now reflects full data-point validity
  (overflow/underflow/unobserved = unavailable).

## 0.5.0

- **Opt-in measurement history** for SPA charts (no external stack needed);
  optional InfluxDB line-protocol push exporter.
- Nine new MCP read tools (programs, sysvars, service/alarm messages, inbox,
  system info, rooms, functions, channels).
- Device-type icons in the device list (proxied from the CCU).
- Persistent "restart required" banner with per-field revert and a
  "Changed settings" overview.
- Grid/list toggle for the device list; search and filters now survive
  navigation.
- Full mobile / responsive pass across the config UI.
- Full EN + DE localisation of the SPA (~190 new keys).

## 0.4.0

- Optional pagination (`page` / `per_page`) on hub list endpoints (programs,
  sysvars, alarm/service messages); existing clients are unaffected.
- MQTT MASTER-paramset writes now work (previously silently dropped).
- CCU system-update panel in Settings → System (firmware state + Install
  button).
- **Device list no longer truncates at 200 devices.**
- In-memory user passwords are now bcrypt-hashed; brute-force rate limiting
  on the login form.
- Configurable MQTT retain-cleanup window (`north.mqtt.retain_cleanup_window_ms`).

## 0.3.0

- **Per-central behaviour toggles** (`centrals[].behavior`, runtime-editable
  in SPA and REST): light last-brightness restore, cover group channel,
  sysvar/program scan gates and markers, sysvar scan interval, firmware check,
  delayed device creation.
- mDNS advertisement enriched with `instance` and `centrals` TXT records for
  client auto-discovery.
- Sidebar now works on phones (off-canvas drawer on narrow screens).

## 0.2.0

- **Home Assistant add-on introduced** — install from the HA add-on store by
  adding `https://github.com/SukramJ/openccu-loom` as a repository. The
  add-on runs with `host_network` (so CCU callbacks reach the daemon),
  persists state in `/data`, and exposes the Config UI via Ingress and port
  8080.
- **CCU / RaspberryMatic add-on** packaging added (separate channel).
- Persistent login sessions survive a daemon restart.
- Contract schema digest on `GET /api/v1/info` for client type-parity
  verification.
- Per-interface install-mode sensor and button on MQTT discovery.
- Virtual-remote press buttons on MQTT discovery.
- Many MQTT discovery correctness fixes (sysvar typing, ENUM lower-casing,
  channel-group switch state, duplicate entity suppression, multi-CCU
  unique_id collisions).

## 0.1.0

Initial Home Assistant add-on release. Packages the OpenCCU-Loom 0.1.0
daemon as a native HA add-on with Ingress support, s6-overlay supervision,
and host-network mode for reliable CCU callback delivery.
