// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/group"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// wantOneEntry fails unless buf holds exactly one entry equal to want in the
// fields a reader of the change log tells changes apart by.
func wantOneEntry(t *testing.T, buf *audit.Buffer, want audit.Entry) {
	t.Helper()
	rows := buf.List(10)
	if len(rows) != 1 {
		t.Fatalf("got %d entries, want 1: %+v", len(rows), rows)
	}
	got := rows[0]
	if got.Action != want.Action || got.Central != want.Central || got.DeviceAddress != want.DeviceAddress ||
		got.Parameter != want.Parameter || got.Note != want.Note || got.User != want.User {
		t.Errorf("entry = %+v\nwant    %+v", got, want)
	}
}

func TestGroupChangesAreRecorded(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*GroupsDomain, *audit.Buffer) {
		t.Helper()
		reg := central.NewRegistry()
		fb := newFakeGroupWriterOps()
		fb.draftTypes = []backends.HeatingGroupType{{ID: "hmip.heating.group", LabelKey: "lblHmip"}}
		fb.seed(3, "Kitchen", "hmip.heating.group")
		registerCentralWithClient(t, reg, client.NewValueWriter(), "ccu-01", fb)
		buf := audit.NewBuffer(10)
		return NewGroupsDomain(reg).SetAuditRecorder(buf), buf
	}
	ctx := auditContext(hmenum.SurfaceWebSocket)

	d, buf := setup(t)
	// The caller names no central; the entry names the one that was used.
	_, err := d.Create(ctx, "", group.CreateInput{Name: "Bath", TypeID: "hmip.heating.group", MemberIDs: []string{"A:1"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionGroupAdmin, Central: "ccu-01", User: "anna", Note: "create Bath (id 100) source=websocket"})

	d, buf = setup(t)
	if err := d.Update(ctx, "ccu-01", 3, group.UpdateInput{Name: "Kitchen 2", MemberIDs: []string{"A:1"}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionGroupAdmin, Central: "ccu-01", User: "anna", Note: "update Kitchen 2 (id 3) source=websocket"})

	d, buf = setup(t)
	if err := d.Delete(ctx, "ccu-01", 99); err == nil {
		t.Fatal("deleting an unknown group succeeded")
	}
	if rows := buf.List(10); len(rows) != 0 {
		t.Fatalf("a failed delete was recorded: %+v", rows)
	}
	if err := d.Delete(ctx, "ccu-01", 3); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionGroupAdmin, Central: "ccu-01", User: "anna", Note: "delete id 3 source=websocket"})
}

// auditNodeAdmin is a nesting system's node admin that can refuse a move. It
// is also the room mutator, which is where the hub looks for it.
type auditNodeAdmin struct {
	recordingAssignments
	moveErr error
}

func (*auditNodeAdmin) CreateNode(_ context.Context, enum taxonomy.EnumID, _ taxonomy.Path, _ string) (taxonomy.Ref, error) {
	return taxonomy.Ref{Enum: enum, Path: "eg/hall"}, nil
}
func (*auditNodeAdmin) RenameNode(context.Context, taxonomy.Ref, string) error { return nil }
func (a *auditNodeAdmin) MoveNode(context.Context, taxonomy.Ref, taxonomy.Path, *int) error {
	return a.moveErr
}
func (*auditNodeAdmin) DeleteNode(context.Context, taxonomy.Ref) error { return nil }

func TestTaxonomyNodeChangesAreRecorded(t *testing.T) {
	t.Parallel()
	name, parent := "Hall", "eg"
	for _, tc := range []struct {
		name    string
		moveErr error
		call    func(context.Context, *TaxonomyAdmin) error
		note    string
	}{
		{"create", nil, func(ctx context.Context, a *TaxonomyAdmin) error {
			_, err := a.CreateNode(ctx, "", "room", "eg", "Hall")
			return err
		}, `taxonomy.create room/eg/hall "Hall"`},
		{"update", nil, func(ctx context.Context, a *TaxonomyAdmin) error {
			return a.UpdateNode(ctx, "", "room", "eg/hall", &name, &parent, nil)
		}, "taxonomy.update room/eg/hall"},
		{"renamed but not moved", errors.New("refused"), func(ctx context.Context, a *TaxonomyAdmin) error {
			if err := a.UpdateNode(ctx, "", "room", "eg/hall", &name, &parent, nil); err == nil {
				return errors.New("the move failure was swallowed")
			}
			return nil
		}, "taxonomy.update room/eg/hall (partial: renamed, not moved)"},
		{"delete", nil, func(ctx context.Context, a *TaxonomyAdmin) error {
			return a.DeleteNode(ctx, "", "room", "eg/hall")
		}, "taxonomy.delete room/eg/hall"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := newRegistryForBackupTest(t)
			reg.List()[0].HubModel.RoomMutator = &auditNodeAdmin{moveErr: tc.moveErr}
			buf := audit.NewBuffer(10)
			if err := tc.call(auditContext(hmenum.SurfaceREST), NewTaxonomyAdmin(reg).SetAuditRecorder(buf)); err != nil {
				t.Fatal(err)
			}
			wantOneEntry(t, buf, audit.Entry{Action: audit.ActionRoomFunction, Central: "c1", User: "anna", Note: tc.note + " source=rest"})
		})
	}
}

func TestCentralLinkChangesAreRecorded(t *testing.T) {
	t.Parallel()
	ctx := auditContext(hmenum.SurfaceREST)
	d, _ := buildTwoPressChannelDomain(t)
	buf := audit.NewBuffer(10)
	if _, err := d.SetAuditRecorder(buf).CreateCentralLinks(ctx, "CHFILT01", ""); err != nil {
		t.Fatalf("create: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{
		Action: audit.ActionCentralLinkAdd, Central: "ccu-chan-filter", DeviceAddress: "CHFILT01",
		User: "anna", Note: "channels=2 source=rest",
	})
	buf = audit.NewBuffer(10)
	if _, err := d.SetAuditRecorder(buf).RemoveCentralLinks(ctx, "CHFILT01", "CHFILT01:2"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{
		Action: audit.ActionCentralLinkRemove, Central: "ccu-chan-filter", DeviceAddress: "CHFILT01:2",
		User: "anna", Note: "channels=1 source=rest",
	})
}

func TestScheduleSwitchIsRecorded(t *testing.T) {
	t.Parallel()
	cu, err := central.New(central.Config{Name: "ccu-01"})
	if err != nil {
		t.Fatal(err)
	}
	reg := central.NewRegistry()
	if err := reg.Register(cu); err != nil {
		t.Fatal(err)
	}
	dev := device.New(device.Config{Address: "VCU0001", Interface: hmenum.InterfaceHmIPRF, InterfaceID: "HmIP-RF"})
	dev.AddChannel("VCU0001:1", 1, "CLIMATECONTROL_RT_TRANSCEIVER", hmenum.ParamsetKeyValues)
	cu.ModelRegistry.Put(dev)
	w := client.NewValueWriter()
	w.Register("ccu-01", "HmIP-RF", &scheduleEnabledFakeOps{})
	buf := audit.NewBuffer(10)
	d := NewSchedulesDomain(reg, w).SetAuditRecorder(buf)
	if err := d.SetScheduleEnabled(auditContext(hmenum.SurfaceWebSocket), "VCU0001", false, "1_1"); err != nil {
		t.Fatalf("SetScheduleEnabled: %v", err)
	}
	wantOneEntry(t, buf, audit.Entry{
		Action: audit.ActionScheduleEnabled, Central: "ccu-01", DeviceAddress: "VCU0001", Parameter: "1_1",
		User: "anna", Note: "enabled=false source=websocket",
	})
}

// TestBackupActionsAreRecorded covers the archive's way out and back in: the
// backup itself is recorded once the archive exists and with the caller of
// the request that is long answered by then.
func TestBackupActionsAreRecorded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reg := newRegistryForBackupTest(t)
		store := &stubBackupStorage{content: map[string]string{}}
		buf := audit.NewBuffer(10)
		a := NewBackupAdapter(reg).SetAuditRecorder(buf)
		a.SetStorage(store)
		ctx, cancel := context.WithCancel(auditContext(hmenum.SurfaceREST))
		defer cancel()

		// A run the system refuses leaves nothing.
		reg.List()[0].SetCreateBackupFn(func(context.Context) (central.BackupArchive, error) {
			return central.BackupArchive{}, errors.New("refused")
		})
		if _, err := a.TriggerBackupForCentral(ctx, "c1"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if rows := buf.List(10); len(rows) != 0 {
			t.Fatalf("a failed backup was recorded: %+v", rows)
		}

		reg.List()[0].SetCreateBackupFn(func(context.Context) (central.BackupArchive, error) {
			return central.BackupArchive{Data: validSbkArchive(t)}, nil
		})
		id, err := a.TriggerBackup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		cancel() // the request is answered; the backup goes on
		synctest.Wait()
		wantOneEntry(t, buf, audit.Entry{Action: audit.ActionBackupCreate, Central: "c1", User: "anna", Note: id + " source=rest"})

		archive := formatBackupID("c1", time.Now())
		store.content[archive] = validBackupArchive(t)
		buf = audit.NewBuffer(10)
		a.SetAuditRecorder(buf)
		if err := a.Stream(auditContext(hmenum.SurfaceREST), archive, io.Discard); err != nil {
			t.Fatal(err)
		}
		wantOneEntry(t, buf, audit.Entry{Action: audit.ActionBackupDownload, Central: "c1", User: "anna", Note: archive + " source=rest"})

		buf = audit.NewBuffer(10)
		a.SetAuditRecorder(buf)
		restorer := &stubBackupRestorer{err: errors.New("refused")}
		a.SetRestorerForCentral("c1", restorer)
		if _, err := a.Restore(auditContext(hmenum.SurfaceREST), archive); err == nil {
			t.Fatal("restore succeeded")
		}
		if rows := buf.List(10); len(rows) != 0 {
			t.Fatalf("a failed restore was recorded: %+v", rows)
		}
		restorer.err = nil
		if _, err := a.Restore(auditContext(hmenum.SurfaceREST), archive); err != nil {
			t.Fatal(err)
		}
		wantOneEntry(t, buf, audit.Entry{Action: audit.ActionBackupRestore, Central: "c1", User: "anna", Note: archive + " source=rest"})
	})
}

// determiningOps answers a calibration run, or refuses it with err.
type determiningOps struct {
	paramsetFakeOps
	err error
}

func (o *determiningOps) DetermineParameter(context.Context, string, hmenum.ParamsetKey, string) (any, error) {
	return 7, o.err
}

func TestParameterDetermineIsRecorded(t *testing.T) {
	t.Parallel()
	reg := newRegistryForBackupTest(t)
	reg.List()[0].ModelRegistry.Put(device.New(device.Config{Address: "DEV", Interface: hmenum.InterfaceBidCosRF, InterfaceID: "BidCos-RF"}))
	ops := &determiningOps{err: errors.New("refused")}
	w := client.NewValueWriter()
	w.Register("c1", "BidCos-RF", ops)
	buf := audit.NewBuffer(4)
	d := NewParameterDeterminerAdapter(reg, w).SetAuditRecorder(buf)
	ctx := auditContext(hmenum.SurfaceREST)
	if _, err := d.DetermineParameter(ctx, "", "DEV:1", "CALIB"); err == nil || buf.Len() != 0 {
		t.Fatalf("err = %v with %d entries, want a refusal and none", err, buf.Len())
	}
	ops.err = nil
	if _, err := d.DetermineParameter(ctx, "", "DEV:1", "CALIB"); err != nil {
		t.Fatal(err)
	}
	wantOneEntry(t, buf, audit.Entry{
		Action: audit.ActionParameterDetermine, Central: "c1", DeviceAddress: "DEV:1", Parameter: "CALIB", User: "anna", Note: "source=rest",
	})
}

// TestLinkAndScheduleWritesAreRecorded covers the four writes every surface
// reaches through these domains.
func TestLinkAndScheduleWritesAreRecorded(t *testing.T) {
	t.Parallel()
	ctx := auditContext(hmenum.SurfaceREST)

	buf := audit.NewBuffer(4)
	links := buildLinksFixtureWithBackend(t, "c1", "LINKDEV01", &linksBackend{}).SetAuditRecorder(buf)
	if err := links.RemoveLink(ctx, "LINKDEV01:2", "PEER:1"); err != nil {
		t.Fatal(err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionLinkRemove, Central: "c1", DeviceAddress: "LINKDEV01", ChannelNo: 2, Peer: "PEER:1", User: "anna"})

	buf = audit.NewBuffer(4)
	reg, w := buildLinkCoercionFixture(t, &linkCoercionFakeBackend{})
	if _, err := NewParamsetsDomain(reg, w).SetAuditRecorder(buf).PutLinkParamset(ctx, "LNK0001:4", "PEER0001:1", linkParamsetTestValues()); err != nil {
		t.Fatal(err)
	}
	if rows := buf.List(4); len(rows) != 1 || rows[0].Action != audit.ActionLinkParamsetWrite || rows[0].Peer != "PEER0001:1" || len(rows[0].Changes) != 4 {
		t.Errorf("entries = %+v, want one link_paramset_write with four changes", rows)
	}

	reg = newRegistryForBackupTest(t)
	dev := device.New(device.Config{Address: "THERMO01", Model: "HM-CC-RT-DN", Interface: hmenum.InterfaceHmIPRF, InterfaceID: "HmIP-RF"})
	dev.AddChannel("THERMO01:1", 1, "CLIMATECONTROL_RT_TRANSCEIVER", hmenum.ParamsetKeyMaster)
	reg.List()[0].ModelRegistry.Put(dev)
	w = client.NewValueWriter()
	w.Register("c1", "HmIP-RF", &paramsetFakeOps{})
	buf = audit.NewBuffer(4)
	schedules := NewSchedulesDomain(reg, w).SetAuditRecorder(buf)
	if err := schedules.SetActiveProfile(ctx, "THERMO01", 1, "P2"); err != nil {
		t.Fatal(err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionActiveProfile, Central: "c1", DeviceAddress: "THERMO01", ChannelNo: 1, User: "anna", Note: "P2"})

	buf = audit.NewBuffer(4)
	schedules.SetAuditRecorder(buf)
	if _, err := schedules.PutClimateSchedule(ctx, "THERMO01", 1, &hmapi.ClimateSchedule{
		Kind: "simple", Domain: "switch",
		SimpleEntries: []hmapi.SimpleScheduleEntry{{SlotNo: 1, Weekdays: []string{"MONDAY"}, Time: "08:00", Level: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionScheduleWrite, Central: "c1", DeviceAddress: "THERMO01", ChannelNo: 1, User: "anna", Note: "simple"})
}
