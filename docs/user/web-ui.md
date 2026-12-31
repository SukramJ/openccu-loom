# Using the Web UI

OpenCCU-Loom ships a browser-based Config UI for inspecting your CCUs, browsing devices, changing values, and configuring devices — no command line needed. This page is a tour of what you can do there.

!!! info "Who this page is for"
    End users who want to manage their Homematic devices from a browser. No Go knowledge or API experience required.

## Opening the UI

By default the web UI listens on port **8119**. In a browser on the same network, open:

```text
http://<host-running-openccu-loom>:8119/
```

### First run

The very first time you open the UI, there is no account yet. You are sent to the **first-run setup** page at `/setup`, where you create the initial administrator account.

```text
http://<host>:8119/setup
```

After that, future visits go through the **login** page at `/login`.

### Logging in

OpenCCU-Loom supports several sign-in methods (local accounts, sessions, and optionally OIDC single sign-on). Which ones are available depends on how the daemon was configured. For the details of accounts, roles, and OIDC, see [Authentication](../admin/auth.md).

!!! tip
    If the page does not load at all, the rich Svelte app may not be built into your binary. A minimal fallback page is served instead and points you back to the same address. In that case check your install per [Getting started](../getting-started.md).

## What the UI lets you do

The app is organised into views. The main ones, and the everyday tasks they cover:

| View | What you do there |
|------|-------------------|
| **Alarm system** | The built-in alarm system: arming, zones, sensors and sirens. See the [Alarm and Security & Safety guide](../alarm-user-guide.md). |
| **Security & Safety** | Smoke, water, tamper and power reporting with its fault state — always on, whether or not the alarm system is configured. See [Security & Safety](../alarm-user-guide.md#12-security-safety). |
| **Devices** | Browse all devices across your CCUs, drill into channels and parameters. **Add device** starts pairing: pick the interface, open the pairing window (on the wired bus: search it), and accept and name a device as it joins. |
| **Device detail** | Inspect one device, read and change its data points, and configure it. |
| **Fleet** | Fleet-wide view across every configured CCU. |
| **Radio & battery** | Review per-device radio signal strength (RSSI), battery level and reachability. |
| **Matter** | Enable exposure of devices to Apple Home / Google Home / Alexa and pair. |
| **Diagnostics** | Check health and troubleshooting information. |
| **Backups** | Manage configuration backups. |
| **Firmware** | View device firmware status and start updates. Administrators also manage the device firmware files stored on a CCU: see which ones are there, read their changelog, fetch newer firmware for your devices from eQ-3 or upload the `.tgz` file yourself, and delete files. Loom contacts eQ-3 only when you search there, or once a day per CCU after you switch on **Search at eQ-3 once a day**, which warns about newer firmware and downloads nothing. eQ-3 learns the CCU's firmware version and the device type you fetch, not a serial number. |
| **New devices** | Newly paired devices waiting to be accepted or released — on every system, with or without a CCU inbox. |
| **Messages** | Pending notices from your CCUs. |
| **Programs / System variables** | Browse CCU programs and system variables. |
| **Groups** | HmIP groups on the CCU and their member devices. |
| **Schedules** | Every device that has a week schedule, with a link to its schedule editor. |
| **Audit log** | Review what changes were made and by whom, and who logged in or failed to. [What is recorded](../admin/auth.md#audit-log). |
| **Log viewer** | Follow the daemon's live log stream (see [Installation & First Steps](../user-guide.md#log-viewer-logs)). |
| **Settings** | Adjust daemon and UI settings, including the interface theme (light / dark / system — the same preference the sidebar toggle cycles), users and API tokens, and the hidden parameters to reveal. |
| **About** | Version, build, add-on stamp and licence information. |
| **Licenses** | Every shipped component with its license, taken from the build's software bill of materials. |

![The OpenCCU-Loom web UI: the navigation sidebar on the left and the Devices view listing discovered devices grouped by interface.](img/web-ui-device-list.png)

Not every view appears on every system:

- **Log viewer** and **Backups** are shown to administrators only.
- **Programs**, **System variables**, **Groups** and **Backups** appear only while at least one connected system offers the feature — an openccu-lite system, for example, has no programs or system variables.
- **Matter** appears only when the Matter bridge is enabled.

An administrator can also hide views under **Settings → Navigation & views**. **Devices**, **Settings** and **About** can never be hidden.

The editor there holds three profiles, one for each place the interface can be opened from:

| Profile | Applies to | Hidden by default |
|---|---|---|
| **Standalone** | anyone who opens the daemon's own address | nothing |
| **Embedded** | the Home Assistant panel, once *Embedded in Home Assistant* is switched on | what Home Assistant provides itself: Matter, CCU connections, sign-in, users, tokens, rooms and functions |
| **openccu-lite** | anyone signed in through the interface of an openccu-lite system | what that system provides itself: users, sign-in (OIDC, CCU login), its own connection, device firmware |

The openccu-lite profile needs no switch. It applies when the box confirmed the session you came with; a browser pointed at the daemon's own port, and a sign-in with a daemon account, keep the standalone profile. Matter stays visible there, because an openccu-lite system has no Matter bridge of its own, and **CCU connections** reappears as soon as the daemon serves a second system. Every default can be changed per profile; hiding a view changes the navigation and no permission.

The sections below cover the tasks most users do.

## Browsing devices, channels, and parameters

Open the **Devices** view to see every device OpenCCU-Loom has discovered across all configured CCUs. If you run more than one CCU, devices are grouped by their CCU name (the `central_name`).

Selecting a device opens its detail view, where you can:

1. See the device's channels.
2. Open a channel to list its **data points** (parameters such as `STATE`, `LEVEL`, `TEMPERATURE`).
3. Read the current value of each data point.

If you are unsure what "device", "channel", and "data point" mean, read [Core concepts](concepts.md) first.

![The device detail view for a wall thermostat: header with model and address, the Overview/Configure/History tabs, and the device and channel parameters page with its expert-mode switch.](img/web-ui-device-detail.png)

## Adding devices

Pair a new device with **Add device** in the **Devices** view: pick the interface, open the pairing window, and put the device into pairing mode.

A wired device (`BidCos-Wired`) has no pairing mode. Connect it to the bus, pick the `BidCos-Wired` interface and choose **Search wired bus**; the devices the search finds appear in the list. Home Assistant has a button for the same search on the CCU's device card when it is connected over MQTT.

A newly paired device is not handed to your other systems straight away. OpenCCU-Loom holds it in two steps, which you find in the add-device dialog and in the **New devices** view. The view is offered on every system — a CCU, an OpenCCU and an openccu-lite box alike; on a CCU it also lists the devices waiting in the CCU's own inbox.

1. **Accept.** The device is listed as *awaiting acceptance*. Accepting it builds it in OpenCCU-Loom: its channels and data points appear. The dialog asks for its name and its rooms and functions right away, so they are set as it is built.
2. **Release.** The device is now listed as *awaiting release*. It is fully usable in the web UI and the API, but MQTT / Home Assistant discovery, the Matter bridge and outbound webhooks do not see it yet. Releasing it publishes it to all of them.

**Accept and release** does both in one go and is the usual choice once the name and the assignments are entered. Choose **Accept** alone when you want to configure more on the device page before it is published; the device then waits under *awaiting release* in the dialog and in the **New devices** view, each with a **Release** button. If the accept works but the release does not, the device stays withheld and is listed as *awaiting release*, so you can release it once the cause is fixed. Assigning the device to a heating group is offered in the accept dialog of the **New devices** view.

A device that only a CCU's own inbox holds (with the hold switched off) is built and published by the accept itself; there is nothing to release.

The order matters because the systems behind those bridges keep the identity they see first: Home Assistant keeps the entity ids of the name a device was discovered with, and a Matter controller keeps its endpoint. Releasing last means they see the name you chose, not the factory name.

The hold only applies to devices paired while OpenCCU-Loom is running. Devices it already knows — your whole installation after an upgrade, or the devices of a CCU you add — are never held.

To publish new devices immediately instead, switch off **Hold new devices until released** in the **Advanced behaviour** section of the central (**Settings → CCUs**, edit the CCU), or set it in the configuration file:

```yaml
centrals:
  - name: my-ccu
    behavior:
      delay_new_device_creation: false
```

Switching the hold off also releases every device that is waiting. The setting is described in the [configuration reference](../admin/configuration.md).

## Changing a value

For writable parameters, the UI gives you a control (a toggle, a slider, an input field) to set a new value. When you confirm, OpenCCU-Loom sends the change to the CCU and the device reacts.

Behind the scenes this is a single write to the parameter
(`PUT /api/v1/devices/{address}/channels/{channel}/data-points/{parameter}/value`); you do not need to call it yourself — the control does it for you.

!!! warning
    Writing a value actuates a **real device**. Make sure you are changing the device you intend to before you confirm.

## Configuring a device (paramsets)

Beyond live values, many devices have **configuration parameters** (the device's settings, as opposed to its current state). On a device's **Configure** tab, **Device and channel parameters** shows them on one page, laid out like the CCU WebUI's *Geräte-/Kanalparameter*: the device parameters first, then one block per channel (*Ch. 1*, *Ch. 2*, …). A channel block also holds the channel's name, rooms, functions and visibility flags. The device parameters and the first channel are open; every other channel loads its parameters from the device when you open its block.

Edits are collected across the whole page. A save bar at the bottom counts them, and **Apply** writes every changed channel; a channel that fails is named, the rest is written. **Cancel** discards all of them.

**Expert mode** (the switch at the top of the page, the same as in **Settings**) also shows untranslated parameters and the raw CCU name of each parameter.

You can also **export** a channel's configuration and **import** it again from the **⋯** menu of its block, which is handy for copying settings between similar devices.

![A channel block of the parameter page: the channel's name, rooms and functions, its hide and lock switches, and its grouped parameters — a temperature offset slider, a maximum-temperature slider, a display-unit selector and a child-lock toggle — with undo, redo and the ⋯ menu.](img/web-ui-channel-config.png)

## Direct links

**Direct links** lists every direct link between two channels, headed *Sender | Link | Receiver* as in the CCU WebUI, and can group the list by sender or by receiver. A device's own links are on its **Configure → Direct links** tab.

- **New link** walks through three steps: the first link partner (any device's channel that can be linked), a compatible second partner, then a name and a description.
- **Edit** opens the link's **profile settings**: the sender's and the receiver's settings, each led by a **profile** (for example *Switch on / off*). A profile shows only the settings it leaves open; *Expert* shows every link parameter, with the settings for a short and for a long keypress in two coloured blocks: side by side where there is room, otherwise one below the other. **Apply** writes both sides together.

## Showing hidden parameters (un-ignore)

Some parameters are hidden by default to keep views clean — see [parameter visibility](concepts.md#parameter-visibility-ignore-un-ignore). **Settings → Advanced → Hidden parameters** lists what is currently hidden and lets you switch individual parameters back on.

The list shows **one row per parameter**, not one row per device. A large installation hides only a few dozen distinct parameters, but each of them occurs on many device models and channels — so the row is the parameter, and you open it to choose where it applies.

1. Open **Settings** and pick the **Hidden parameters** tab.
2. Find the parameter you need — type part of its name, its translated label, or a device model into the search box.
3. Switch it on with the checkbox at the start of the row. That enables it **for every device**.
4. To be more selective, expand the row with the chevron on the right and tick a single device model, or a single channel of that model.
5. Click **Save**.

![The Hidden parameters tab: category filter chips with counts, the search box, and a parameter row expanded to show its device models and channels.](img/web-ui-hidden-parameters.png)

### If you cannot find a parameter

Most hidden parameters are internal plumbing — diagnostic bits, service values the CCU marks as internal, and the individual cells of week profiles. Those categories **start collapsed**, so the list opens on the parameters that are usually worth a decision.

A line under the filter tells you how many rows are currently hidden and offers **Show all**. You can also click the category chips to filter to exactly the categories you want; each chip shows how many parameters it holds.

The category on each row names the rule that hid the parameter:

| Category | Meaning |
| --- | --- |
| **Channel mode** | The channel's operation mode excludes it. Changing the mode reveals it without an un-ignore entry — usually the better fix. |
| **MASTER setting** | A configuration value outside the list of MASTER parameters shown by default. |
| **Week profile** | One cell of a week profile (`P1_ENDTIME_MONDAY_1`, `01_WP_LEVEL`). A single thermostat has hundreds; edit the profile in the schedule editor instead. |
| **Used internally** | The value exists and is used elsewhere — a maintenance channel or a combined data point — but is not shown on its own. |
| **Device-specific** | Suppressed for this device model in particular. |
| **Excluded**, **Name prefix**, **Name suffix** | On the built-in exclusion list, or matching a suppressed name pattern such as `*_STATUS`, `*_RESULT`, `ERR_TTM_*`. |
| **Internal**, **Diagnostic bit** | The CCU marks it as an internal service value, or it is a read-only bit the CCU never reports on its own. |

### Three-state checkboxes

A row's checkbox has three states: empty (off), checked (on for every device), and a dash (on for some device models or channels only). The right-hand column tells you which — *All devices*, or how many scopes are active.

### Patterns without a matching parameter

If you previously enabled a parameter that no device in your installation carries any more — a device you removed, or a hand-typed entry with a typo — it appears in a separate **Patterns without a matching parameter** list at the bottom instead of disappearing. Saving never drops those silently; remove them yourself with the ✕ button.

Once un-ignored, the parameter shows up in the device's data-point list and is published to MQTT, REST, and the other north-bound bridges like any other data point.

## Change log and measurement recording

The device detail view has a **History** tab with the device's change
log: who changed which configuration parameter, and when.

The same tab lets you choose, per numeric data point, whether its values
are forwarded to your time-series store. Forwarding is **opt-in**:
nothing is sent until you enable it (`north.measurements` in the
configuration), and the choice appears only then. The Config UI draws
no charts; chart the measurements in the store they are sent to.

## Where a device appears, and why not

The device detail view has a **Projection** tab. It answers, for this one
device, how it appears on each plane the daemon bridges it to:

- **Matter** — which channels became endpoints, with their endpoint number
  and device type.
- **Home Assistant (MQTT discovery)** — which entities are announced, with
  their config topic.
- **Measurement forwarding** — which values are sent to your time-series
  store, with the measurement and tags they are written under.
- **MQTT (raw topics)** — which retained status topics exist for the
  device, with the topic of each.
- **REST** — which data points the REST data-point list carries, with
  their path.

The tab is a matrix: one row per subject of a channel (the channel's own
entity, each parameter, its schedule, its key-press events), one column
per plane. A filled dot means *published*, a half dot *carried* by another
entry (a battery reported through its device's endpoint, a parameter that
is part of its channel's entity), a ring *left out*.

- It opens on what appears somewhere. Two switches bring in the rest:
  rows no plane carries, and configuration parameters.
- Open a row to see the name it has on each plane, with a copy button, or
  the rule that leaves it out and a link to the setting behind that rule.
- **Left out, by rule** below the matrix counts everything a plane leaves
  out per rule; **Show rows** lists the rows behind one.
- A plane that is switched off is named above the matrix with the reason.

The tab reads and changes nothing. To change what is published, use the
setting the rule names: the channel's hidden switch, the Matter exposure
list, the recording choice on the History tab.

## Health and diagnostics

The **Diagnostics** view shows the daemon's overall health and connection status to each CCU and interface — useful when a device seems unresponsive or a CCU dropped offline. There is also a server-rendered `/health` page if you only need a quick up/down check.

For deeper operational topics (log levels, captures, metrics), see [Observability](../admin/observability.md).

## Where to go next

- [Getting started](../getting-started.md) — install and first run.
- [Authentication](../admin/auth.md) — accounts, roles, and OIDC.
- [Core concepts](concepts.md) — the device model in plain language.
- [Multi-CCU](multi-ccu.md) — running several CCUs at once.
