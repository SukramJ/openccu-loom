// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

// ws_broadcast_emitter_test.go — WS-broadcast emitter binding
//
// TestWSCommandsMatchPinnedSchema (wsapi_schema_test.go) exempts every
// `kind: "broadcast"` entry from the registered-command match, because
// broadcasts are server-pushed via hub.Publish rather than dispatched
// through router.Register — there was previously no structural test
// binding the 23 documented broadcasts to a real production emitter.
// TestEventTypeStringsStable (event_catalogue_test.go) only pins the
// wire-level string of 9 of them.
//
// This file closes that gap with a hand-curated wiring table: for each
// broadcast in assets/wsapi.json it names the production source file(s)
// that carry the emitter and a set of literal tokens that must appear
// there. Where the wire identity is a typed Go constant (an
// hmevent.EventType or go-fabric-ui's fabricui.Event* type under the
// `node.` prefix), the
// table additionally pins the constant's value against the schema name
// at compile time — a renamed or re-valued constant fails the build or
// the assertion, not silently. A declared broadcast with no matching
// entry, or an entry whose tokens no longer appear in its file(s), means
// the emitter was renamed or removed without updating the schema — this
// test is the tripwire.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric-ui/fabricui"

	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// wsBroadcastEmitter documents where a broadcast's production emitter
// lives and what the wire source must literally contain to prove it is
// still wired to a real hub.Publish call site.
type wsBroadcastEmitter struct {
	// Files lists the repo-relative source file(s) whose concatenated
	// content must contain every entry in Tokens.
	Files []string
	// Tokens are literal (whitespace-normalized) Go source snippets
	// that must each appear somewhere across Files. A missing token
	// means the emitter code moved or was deleted.
	Tokens []string
	// WireValue, when non-empty, is the compile-time-resolved wire
	// identity (an hmevent.EventType string value or go-fabric-ui's
	// event type under the `node.` prefix) that must equal the broadcast
	// name. Left empty for the three hub-model-singleton broadcasts
	// whose wire identity is an unexported local constant in the ws
	// package (checked only via Tokens below).
	WireValue string
}

// wsBroadcastEmitters is the wiring table: one entry per `kind:
// "broadcast"` name declared in assets/wsapi.json.
var wsBroadcastEmitters = map[string]wsBroadcastEmitter{
	"central.state_changed": {
		Files:     []string{"internal/north/rest/ws/payloads.go"},
		Tokens:    []string{"func (h *Hub) PublishCentralStateChanged", "h.Publish(Event{", "string(hmevent.EventTypeCentralStateChanged)"},
		WireValue: string(hmevent.EventTypeCentralStateChanged),
	},
	"central.readiness_changed": {
		Files:     []string{"internal/north/rest/ws/payloads.go"},
		Tokens:    []string{"func (h *Hub) PublishCentralReadinessChanged", "h.Publish(Event{", "string(hmevent.EventTypeCentralReadinessChanged)"},
		WireValue: string(hmevent.EventTypeCentralReadinessChanged),
	},
	"central.features_changed": {
		Files:     []string{"internal/north/rest/ws/payloads.go"},
		Tokens:    []string{"func (h *Hub) PublishCentralFeaturesChanged", "h.Publish(Event{", "string(hmevent.EventTypeCentralFeaturesChanged)"},
		WireValue: string(hmevent.EventTypeCentralFeaturesChanged),
	},
	"custom_data_point.state_changed": {
		Files:     []string{"internal/north/rest/ws/payloads.go"},
		Tokens:    []string{"func (h *Hub) PublishCustomDataPointStateChangedKind", "h.Publish(Event{", "string(hmevent.EventTypeCustomDataPointStateChanged)"},
		WireValue: string(hmevent.EventTypeCustomDataPointStateChanged),
	},
	"datapoint.value_changed": {
		Files:     []string{"internal/north/rest/ws/payloads.go"},
		Tokens:    []string{"func (h *Hub) PublishDataPointValueChanged", "h.Publish(Event{", "string(hmevent.EventTypeDataPointValueChanged)"},
		WireValue: string(hmevent.EventTypeDataPointValueChanged),
	},
	"datapoint.optimistic_rolled_back": {
		Files:     []string{"internal/north/rest/ws/optimistic_rollback.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDataPointOptimisticRolled)"},
		WireValue: string(hmevent.EventTypeDataPointOptimisticRolled),
	},
	"device.created": {
		Files:     []string{"internal/north/rest/ws/device_lifecycle.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDeviceCreated)"},
		WireValue: string(hmevent.EventTypeDeviceCreated),
	},
	// The availability frame has no hmevent.EventType of its own: the
	// domain carries every device-lifecycle transition on one event with
	// a sub-type discriminator, so the wire identity is a ws-package-local
	// constant pinned via Tokens.
	"device.availability_changed": {
		Files: []string{"internal/north/rest/ws/device_lifecycle.go"},
		Tokens: []string{
			"hub.Publish(Event{",
			"hmenum.DeviceLifecycleSubtypeAvailabilityChanged",
			`broadcastDeviceAvailabilityChanged = "device.availability_changed"`,
		},
		WireValue: "device.availability_changed",
	},
	"diagnosis.changed": {
		Files:     []string{"internal/north/rest/ws/diagnosis_changed.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDiagnosisChanged)"},
		WireValue: string(hmevent.EventTypeDiagnosisChanged),
	},
	"device.refreshed": {
		Files:     []string{"internal/north/rest/ws/device_refreshed.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDeviceRefreshed)"},
		WireValue: string(hmevent.EventTypeDeviceRefreshed),
	},
	"device.removed": {
		Files:     []string{"internal/north/rest/ws/device_lifecycle.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDeviceRemoved)"},
		WireValue: string(hmevent.EventTypeDeviceRemoved),
	},
	"device.released": {
		Files:     []string{"internal/north/rest/ws/device_lifecycle.go"},
		Tokens:    []string{"hub.Publish(Event{", "broadcastDeviceReleased"},
		WireValue: "device.released",
	},
	// Emitted from the event bridge rather than the ws package: the rename
	// arrives on the domain bus and the MQTT re-publish rides the same
	// handler, so keeping both arms in one place is what stops one plane
	// learning about a rename the other missed.
	"device.metadata_changed": {
		Files:     []string{"internal/central/adapter/eventbridge.go"},
		Tokens:    []string{"func (b *EventBridge) publishDeviceMetadataChangedWS", "b.wsHub.Publish(ws.Event{", "string(hmevent.EventTypeDeviceMetadataChanged)"},
		WireValue: string(hmevent.EventTypeDeviceMetadataChanged),
	},
	// Emitted from the event bridge beside the metadata frame: the change
	// arrives on the domain bus from the firmware description refresh.
	"device.firmware_changed": {
		Files:     []string{"internal/central/adapter/eventbridge.go"},
		Tokens:    []string{"func (b *EventBridge) publishDeviceFirmwareChangedWS", "b.wsHub.Publish(ws.Event{", "string(hmevent.EventTypeDeviceFirmwareChanged)"},
		WireValue: string(hmevent.EventTypeDeviceFirmwareChanged),
	},
	// No hmevent.EventType of its own: a week-profile change reaches the
	// bridge through the profile's OnChange callback, not the domain bus,
	// so the wire identity is a literal pinned via Tokens.
	"schedules.changed": {
		Files: []string{"internal/central/adapter/eventbridge.go"},
		Tokens: []string{
			"func (b *EventBridge) publishScheduleChangedWS",
			"b.wsHub.Publish(ws.Event{",
			`Type:  "schedules.changed"`,
		},
		WireValue: "schedules.changed",
	},
	"device.trigger": {
		Files:     []string{"internal/north/rest/ws/device_trigger.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeDeviceTrigger)"},
		WireValue: string(hmevent.EventTypeDeviceTrigger),
	},
	"hub.program_executed": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeProgramExecuted)"},
		WireValue: string(hmevent.EventTypeProgramExecuted),
	},
	"hub.program_changed": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeProgramChanged)"},
		WireValue: string(hmevent.EventTypeProgramChanged),
	},
	"hub.sysvar_changed": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeSysvarChanged)"},
		WireValue: string(hmevent.EventTypeSysvarChanged),
	},
	"hub.install_mode_changed": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeInstallModeChanged)"},
		WireValue: string(hmevent.EventTypeInstallModeChanged),
	},
	"hub.alarm_message": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", "string(hmevent.EventTypeAlarmMessage)"},
		WireValue: string(hmevent.EventTypeAlarmMessage),
	},
	"hub.service_message": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", "string(hmevent.EventTypeServiceMessage)"},
		WireValue: string(hmevent.EventTypeServiceMessage),
	},
	"hub.inbox_changed": {
		Files:  []string{"internal/north/rest/ws/hub_events.go"},
		Tokens: []string{"s.hub.Publish(Event{", "eventTypeInboxChanged", `eventTypeInboxChanged = "hub.inbox_changed"`},
	},
	"hub.metrics_changed": {
		Files:  []string{"internal/north/rest/ws/hub_events.go"},
		Tokens: []string{"s.hub.Publish(Event{", "eventTypeMetricsChanged", `eventTypeMetricsChanged = "hub.metrics_changed"`},
	},
	"connectivity.changed": {
		Files:     []string{"internal/north/rest/ws/hub_events.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeConnectivityChanged)"},
		WireValue: string(hmevent.EventTypeConnectivityChanged),
	},
	"hub.system_update_changed": {
		Files:  []string{"internal/north/rest/ws/hub_events.go"},
		Tokens: []string{"s.hub.Publish(Event{", "eventTypeSystemUpdateChanged", `eventTypeSystemUpdateChanged = "hub.system_update_changed"`},
	},
	"system.status_changed": {
		Files:     []string{"internal/north/rest/ws/system_status.go"},
		Tokens:    []string{"hub.Publish(Event{", "string(hmevent.EventTypeSystemStatusChanged)"},
		WireValue: string(hmevent.EventTypeSystemStatusChanged),
	},
	// alarm_panel.* broadcasts: emitted by AlarmPanelSubscriber off the
	// daemon-level alarm bus. The wire identity is a ws-package-local
	// unexported constant (the `alarm.` broadcast namespace, distinct from
	// the `alarm_panel.` hmevent tags), so WireValue is the literal name and
	// the constant declaration is pinned via Tokens.
	"alarm.state_changed": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmStateChanged = "alarm.state_changed"`},
		WireValue: "alarm.state_changed",
	},
	"alarm.countdown": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmCountdown = "alarm.countdown"`},
		WireValue: "alarm.countdown",
	},
	"alarm.readiness_changed": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmReadinessChanged = "alarm.readiness_changed"`},
		WireValue: "alarm.readiness_changed",
	},
	"alarm.triggered": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmTriggered = "alarm.triggered"`},
		WireValue: "alarm.triggered",
	},
	"alarm.notification": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmNotification     = "alarm.notification"`},
		WireValue: "alarm.notification",
	},
	"alarm.journal_appended": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmJournalAppended = "alarm.journal_appended"`},
		WireValue: "alarm.journal_appended",
	},
	"alarm.walktest_progress": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmWalkTestProgress = "alarm.walktest_progress"`},
		WireValue: "alarm.walktest_progress",
	},
	"alarm.health_changed": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmHealthChanged = "alarm.health_changed"`},
		WireValue: "alarm.health_changed",
	},
	"alarm.panel_changed": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmPanelChanged     = "alarm.panel_changed"`},
		WireValue: "alarm.panel_changed",
	},
	"alarm.reminder": {
		Files:     []string{"internal/north/rest/ws/alarm_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastAlarmReminder = "alarm.reminder"`},
		WireValue: "alarm.reminder",
	},
	// security.* broadcasts: emitted by SecuritySubscriber off the
	// daemon-level Security & Safety bus. Unlike the alarm family the wire
	// names equal the hmevent tags, so WireValue resolves through
	// hmevent rather than repeating a literal.
	"security.state_changed": {
		Files:     []string{"internal/north/rest/ws/security_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastSecurityStateChanged = "security.state_changed"`},
		WireValue: string(hmevent.EventTypeSecurityStateChanged),
	},
	"security.class_changed": {
		Files:     []string{"internal/north/rest/ws/security_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastSecurityClassChanged = "security.class_changed"`},
		WireValue: string(hmevent.EventTypeSecurityClassChanged),
	},
	"security.zone_changed": {
		Files:     []string{"internal/north/rest/ws/security_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastSecurityZoneChanged  = "security.zone_changed"`},
		WireValue: string(hmevent.EventTypeSecurityZoneChanged),
	},
	"security.fault_changed": {
		Files:     []string{"internal/north/rest/ws/security_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastSecurityFaultChanged = "security.fault_changed"`},
		WireValue: string(hmevent.EventTypeSecurityFaultChanged),
	},
	"security.notification": {
		Files:     []string{"internal/north/rest/ws/security_events.go"},
		Tokens:    []string{"s.hub.Publish(Event{", `broadcastSecurityNotification = "security.notification"`},
		WireValue: string(hmevent.EventTypeSecurityNotification),
	},
	"node.fabric_added": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicFabricAdded = "node.fabric_added"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventFabricAdded,
	},
	"node.fabric_removed": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicFabricRemoved = "node.fabric_removed"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventFabricRemoved,
	},
	"node.window_opened": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicWindowOpened = "node.window_opened"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventWindowOpened,
	},
	"node.window_closed": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicWindowClosed = "node.window_closed"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventWindowClosed,
	},
	"node.endpoints_changed": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicEndpointsChanged = "node.endpoints_changed"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "closers = append(closers, wireMatterNodeEvents(bundle.events, nil, wsHub, auditRec), bundle.rt.release)", "bundle.events.Publish(ctx, fabricui.Event{Type: fabricui.EventEndpointsChanged"},
		WireValue: "node." + fabricui.EventEndpointsChanged,
	},
	"node.exposure_changed": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicExposureChanged = "node.exposure_changed"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "closers = append(closers, wireMatterNodeEvents(bundle.events, nil, wsHub, auditRec), bundle.rt.release)", "Events:           bundle.events,"},
		WireValue: "node." + fabricui.EventExposureChanged,
	},
	"node.surface_changed": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicSurfaceChanged   = "node.surface_changed"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventSurfaceChanged,
	},
	"node.diagnostic_report": {
		Files: []string{
			"cmd/openccu-loom/matter_node_events.go",
			"cmd/openccu-loom/daemon_matter.go",
		},
		Tokens:    []string{`nodeTopicDiagnosticReport = "node.diagnostic_report"`, "hub.Publish(ws.Event{", "nt, known := nodeTopics[ev.Type]", "Topic:    nt.topic,", "Audience: nt.audience,", "unsubs = append(unsubs, fabricui.ObserveNode(n, sink))", "return wireMatterNodeEvents(nil, n, wsHub, auditRec)"},
		WireValue: "node." + fabricui.EventDiagnosticReport,
	},
	"pairing.requests_changed": {
		Files: []string{
			"internal/north/rest/ws/pairing_events.go",
			"cmd/openccu-loom/pairing_wiring.go",
		},
		Tokens: []string{
			`broadcastPairingRequestsChanged = "pairing.requests_changed"`,
			"func (h *Hub) PublishPairingRequestsChanged",
			"h.Publish(Event{",
			"hub.PublishPairingRequestsChanged(",
		},
		WireValue: "pairing.requests_changed",
	},
	"addon_update.state_changed": {
		Files: []string{
			"internal/north/rest/ws/addon_update_events.go",
			"cmd/openccu-loom/addon_update_wiring.go",
		},
		Tokens: []string{
			`broadcastAddonUpdateStateChanged = "addon_update.state_changed"`,
			"func (h *Hub) PublishAddonUpdateStateChanged",
			"h.Publish(Event{",
			"hub.PublishAddonUpdateStateChanged(",
		},
		WireValue: "addon_update.state_changed",
	},
	// The only broadcast whose emitter lives in the shutdown sequence
	// rather than in a subscriber: it is the daemon announcing its own
	// stop, so the wiring that has to hold is awaitShutdown calling it
	// *before* the north-bound servers are torn down.
	"daemon_status.changed": {
		Files: []string{
			"internal/north/rest/ws/daemon_status_events.go",
			"cmd/openccu-loom/daemon_north.go",
		},
		Tokens: []string{
			`broadcastDaemonStatusChanged = "daemon_status.changed"`,
			"func (h *Hub) PublishDaemonShuttingDown",
			"h.Publish(Event{",
			"wsHub.PublishDaemonShuttingDown(",
		},
		WireValue: "daemon_status.changed",
	},
}

// normalizeWSTokens collapses runs of whitespace to single spaces so a
// token match survives gofmt's struct-literal column re-alignment
// (adding or removing a field elsewhere in the same composite literal
// shifts the padding around every `Key:` in that block, but never the
// token sequence itself).
func normalizeWSTokens(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TestWSBroadcastsHaveProductionEmitter asserts every `kind: "broadcast"`
// entry in assets/wsapi.json has a wiring-table entry in
// wsBroadcastEmitters, that the entry's files exist and contain every
// required token, and — where a typed Go wire constant is available —
// that the constant's value equals the schema's broadcast name.
func TestWSBroadcastsHaveProductionEmitter(t *testing.T) {
	t.Parallel()

	schema := loadWSSchema(t)
	root := repoRoot(t)

	schemaBroadcasts := map[string]bool{}
	for _, cmd := range schema.Commands {
		if cmd.Kind == "broadcast" {
			schemaBroadcasts[cmd.Name] = true
		}
	}
	if len(schemaBroadcasts) == 0 {
		t.Fatal("no broadcast entries found in wsapi.json — schema parsing regressed")
	}

	var missingEntry []string
	for name := range schemaBroadcasts {
		if _, ok := wsBroadcastEmitters[name]; !ok {
			missingEntry = append(missingEntry, name)
		}
	}
	sort.Strings(missingEntry)
	if len(missingEntry) > 0 {
		t.Errorf("broadcasts declared in wsapi.json with no wiring-table entry in "+
			"wsBroadcastEmitters — add an entry naming the production emitter:\n  %s",
			strings.Join(missingEntry, "\n  "))
	}

	var orphanEntry []string
	for name := range wsBroadcastEmitters {
		if !schemaBroadcasts[name] {
			orphanEntry = append(orphanEntry, name)
		}
	}
	sort.Strings(orphanEntry)
	if len(orphanEntry) > 0 {
		t.Errorf("wsBroadcastEmitters entries with no matching broadcast in wsapi.json — "+
			"remove the stale entry or restore the schema row:\n  %s",
			strings.Join(orphanEntry, "\n  "))
	}

	names := make([]string, 0, len(wsBroadcastEmitters))
	for name := range wsBroadcastEmitters {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		emitter := wsBroadcastEmitters[name]
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if !schemaBroadcasts[name] {
				// Already reported as an orphan entry above; skip the
				// file/token checks so this sub-test doesn't pile on
				// redundant failures for a stale table row.
				t.Skip("no matching schema broadcast (see orphan-entry failure)")
			}
			if emitter.WireValue != "" && emitter.WireValue != name {
				t.Errorf("wire value %q does not match schema broadcast name %q", emitter.WireValue, name)
			}
			if len(emitter.Files) == 0 {
				t.Fatal("wiring-table entry has no Files")
			}

			var content strings.Builder
			for _, rel := range emitter.Files {
				b, err := os.ReadFile(filepath.Join(root, rel))
				if err != nil {
					t.Fatalf("read %s: %v", rel, err)
				}
				content.Write(b)
				content.WriteByte('\n')
			}
			haystack := normalizeWSTokens(content.String())

			var missingTokens []string
			for _, tok := range emitter.Tokens {
				if !strings.Contains(haystack, normalizeWSTokens(tok)) {
					missingTokens = append(missingTokens, tok)
				}
			}
			if len(missingTokens) > 0 {
				t.Errorf("broadcast %q: emitter token(s) not found in %v — the emitter moved, was "+
					"renamed, or was deleted; update the production code or the wiring table:\n  %s",
					name, emitter.Files, strings.Join(missingTokens, "\n  "))
			}
		})
	}

	t.Logf("TestWSBroadcastsHaveProductionEmitter: %d broadcasts, %d wiring-table entries — all bound",
		len(schemaBroadcasts), len(wsBroadcastEmitters))
}
