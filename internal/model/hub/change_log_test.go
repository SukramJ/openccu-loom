// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func surfaceContext(surface hmenum.Surface) context.Context {
	return hmreqctx.WithSurface(audit.WithActor(context.Background(), audit.Actor{User: "anna"}), surface)
}

// auditedHub is a hub "ccu" holding one object of each kind whose backends
// answer err. The recorder arrives after the objects, as it does in the
// daemon, where a hub can be filled before the seam hands it over.
func auditedHub(err error) (*Hub, *audit.Buffer) {
	h := NewHub("ccu")
	h.PutProgram(NewProgram("ccu", "P1", "Morning", "", false, &deleterStub{deleteErr: err}))
	h.PutProgram(NewProgram("ccu", "P2", "Evening", "", false, &errProgramWriter{err: err}))
	sv := NewSysvar("ccu", "Mode", "", hmenum.HubValueTypeString, &errSysvarWriter{err: err})
	sv.OnValue(hmtypes.StringValue("old"))
	h.PutSysvar(sv)
	h.PutInstallMode(NewInstallMode("HmIP-RF", &stubLocalInstallWriter{err: err}))
	h.PutInstallMode(NewInstallMode("BidCos-RF", &errInstallWriter{err: err}))
	h.SysvarMutator = &stubSysvarMutator{createErr: err, updateErr: err, deleteErr: err}
	h.BackupTrigger = &stubBackupTrigger{triggerErr: err}
	h.FirmwareUpdater = &stubFirmwareUpdater{err: err}
	h.Update.SetFirmwareUpdater(h.FirmwareUpdater)
	bulk := &stubBulkAck{alarmCount: 3, serviceCount: 2, alarmErr: err, serviceErr: err}
	h.Messages.SetAcknowledgers(&errAck{err: err}, bulk)
	h.ServiceMessages.SetAcknowledgers(&errAck{err: err}, bulk)
	h.ServiceMessages.SetSuppressor(&stubSuppressor{err: err})
	h.ServiceMessages.Replace([]ServiceMessage{{
		ID: "s1", Address: "ABC:0", Parameter: "LOWBAT", InterfaceID: "HmIP-RF", Quittable: true, Timestamp: time.Now(),
	}})
	buf := audit.NewBuffer(10)
	h.SetAuditRecorder(buf)
	return h, buf
}

// TestHubChangesAreRecordedOnce drives every change a surface can ask the
// hub for and wants exactly one entry for each, and none for a refused one.
func TestHubChangesAreRecordedOnce(t *testing.T) {
	t.Parallel()
	const key = "0110C8531D0952D8D73E1194E95B5F19"
	program := func(h *Hub, id string) *Program { p, _ := h.Program(id); return p }
	window := func(h *Hub, id string) *InstallMode { m, _ := h.InstallModeDP(id); return m }
	for _, tc := range []struct {
		name string
		call func(context.Context, *Hub) error
		want audit.Entry
	}{
		{
			"program active", func(ctx context.Context, h *Hub) error { return program(h, "P2").SetEnabled(ctx, false) },
			audit.Entry{Action: audit.ActionProgramActive, Note: "program Evening (P2) active=false"},
		},
		{
			"program delete", func(ctx context.Context, h *Hub) error { return h.DeleteProgramRemote(ctx, "P1") },
			audit.Entry{Action: audit.ActionProgramDelete, Note: "delete program Morning (P1)"},
		},
		{"sysvar create", func(ctx context.Context, h *Hub) error {
			return h.CreateSysvarRemote(ctx, SysvarCreateSpec{Name: "New", ValueType: "BOOL"})
		}, audit.Entry{Action: audit.ActionSysvarCreate, Parameter: "New", Note: "type=BOOL"}},
		{"sysvar update", func(ctx context.Context, h *Hub) error {
			return h.UpdateSysvarRemote(ctx, SysvarUpdateSpec{Name: "Mode", NewName: "Mode 2", Unit: "x"})
		}, audit.Entry{Action: audit.ActionSysvarUpdate, Parameter: "Mode", Note: `name="Mode 2" unit`}},
		{
			"sysvar delete", func(ctx context.Context, h *Hub) error { return h.DeleteSysvarRemote(ctx, "Mode") },
			audit.Entry{Action: audit.ActionSysvarDelete, Parameter: "Mode"},
		},
		{"sysvar value", func(ctx context.Context, h *Hub) error {
			sv, _ := h.Sysvar("Mode")
			return sv.Set(ctx, hmtypes.StringValue("new"))
		}, audit.Entry{
			Action: audit.ActionSysvarWrite, Parameter: "Mode",
			Changes: []audit.Change{{Parameter: "Mode", Before: "old", After: "new"}},
		}},
		{
			"backup on the system", func(ctx context.Context, h *Hub) error { return h.TriggerBackupRemote(ctx) },
			audit.Entry{Action: audit.ActionBackupCreate, Note: "kept on the system"},
		},
		{
			"firmware update", func(ctx context.Context, h *Hub) error { return h.TriggerFirmwareUpdateRemote(ctx) },
			audit.Entry{Action: audit.ActionSystemFirmwareUpdate},
		},
		{
			"firmware install", func(ctx context.Context, h *Hub) error { return h.Update.Install(ctx) },
			audit.Entry{Action: audit.ActionSystemFirmwareUpdate},
		},
		{
			"alarm message", func(ctx context.Context, h *Hub) error { return h.Messages.Acknowledge(ctx, "a1") },
			audit.Entry{Action: audit.ActionMessageAcknowledge, Note: "alarm message id=a1"},
		},
		{
			"all alarm messages", func(ctx context.Context, h *Hub) error { _, err := h.Messages.AcknowledgeAll(ctx); return err },
			audit.Entry{Action: audit.ActionMessageAcknowledge, Note: "all alarm messages count=3"},
		},
		{
			"service message", func(ctx context.Context, h *Hub) error { return h.ServiceMessages.Acknowledge(ctx, "s1") },
			audit.Entry{Action: audit.ActionMessageAcknowledge, Note: "service message id=s1"},
		},
		{
			"all service messages", func(ctx context.Context, h *Hub) error { _, err := h.ServiceMessages.AcknowledgeAll(ctx); return err },
			audit.Entry{Action: audit.ActionMessageAcknowledge, Note: "all service messages count=2"},
		},
		{
			"suppress", func(ctx context.Context, h *Hub) error { return h.ServiceMessages.Disable(ctx, "s1") },
			audit.Entry{Action: audit.ActionMessageSuppress, DeviceAddress: "ABC:0", Parameter: "LOWBAT", Note: "suppressed=true"},
		},
		{"unsuppress", func(ctx context.Context, h *Hub) error {
			return h.ServiceMessages.Unsuppress(ctx, "HmIP-RF", "ABC:0", "LOWBAT")
		}, audit.Entry{Action: audit.ActionMessageSuppress, DeviceAddress: "ABC:0", Parameter: "LOWBAT", Note: "suppressed=false"}},
		{
			"pairing window", func(ctx context.Context, h *Hub) error { return window(h, "BidCos-RF").Enable(ctx, time.Minute) },
			audit.Entry{Action: audit.ActionInstallMode, Note: "enable interface=BidCos-RF seconds=60"},
		},
		{"pairing window for a device", func(ctx context.Context, h *Hub) error {
			return window(h, "BidCos-RF").EnableForDevice(ctx, time.Minute, "DEV")
		}, audit.Entry{Action: audit.ActionInstallMode, Note: "enable interface=BidCos-RF seconds=60"}},
		{
			"pairing window closed", func(ctx context.Context, h *Hub) error { return window(h, "BidCos-RF").Disable(ctx) },
			audit.Entry{Action: audit.ActionInstallMode, Note: "disable interface=BidCos-RF"},
		},
		// The whole entry is compared, so the device key cannot hide in it.
		{"local teach-in", func(ctx context.Context, h *Hub) error {
			return window(h, "HmIP-RF").EnableLocal(ctx, time.Minute, "3014F711A061A7D569892A67", key)
		}, audit.Entry{
			Action: audit.ActionInstallModeLocal, DeviceAddress: "3014F711A061A7D569892A67",
			Note: "local teach-in (SGTIN whitelist) interface=HmIP-RF",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := surfaceContext(hmenum.SurfaceWebSocket)
			h, buf := auditedHub(nil)
			if err := tc.call(ctx, h); err != nil {
				t.Fatal(err)
			}
			rows := buf.List(10)
			if len(rows) != 1 {
				t.Fatalf("got %d entries, want 1: %+v", len(rows), rows)
			}
			got := rows[0]
			got.ID, got.Timestamp = 0, time.Time{}
			want := tc.want
			want.Central, want.User = "ccu", "anna"
			want.Note = audit.SourceNote(ctx, want.Note)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("entry = %+v\nwant    %+v", got, want)
			}

			h, buf = auditedHub(errors.New("refused"))
			if err := tc.call(ctx, h); err == nil {
				t.Fatal("the refused change reported success")
			}
			if rows := buf.List(10); len(rows) != 0 {
				t.Errorf("a refused change was recorded: %+v", rows)
			}
		})
	}
}

// TestSysvarValueFromTheBrokerIsNotRecorded holds the line between a value a
// person set and the writes of automations: a broker names no person.
func TestSysvarValueFromTheBrokerIsNotRecorded(t *testing.T) {
	t.Parallel()
	h, buf := auditedHub(nil)
	sv, _ := h.Sysvar("Mode")
	if err := sv.Set(hmreqctx.WithSurface(context.Background(), hmenum.SurfaceMQTT), hmtypes.StringValue("new")); err != nil {
		t.Fatal(err)
	}
	if rows := buf.List(10); len(rows) != 0 {
		t.Errorf("recorded: %+v", rows)
	}
}

// TestHubAuditTeardown takes the recorder away again.
func TestHubAuditTeardown(t *testing.T) {
	t.Parallel()
	h, _ := auditedHub(nil)
	buf := audit.NewBuffer(10)
	h.SetAuditRecorder(buf)()
	if err := h.TriggerBackupRemote(surfaceContext(hmenum.SurfaceREST)); err != nil {
		t.Fatal(err)
	}
	if rows := buf.List(10); len(rows) != 0 {
		t.Errorf("recorded after the teardown: %+v", rows)
	}
}
