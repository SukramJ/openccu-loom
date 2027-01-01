// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/addonupdate"
	"github.com/SukramJ/openccu-loom/internal/alarm"
	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	centralpkg "github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/cachereset"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/diagnostics"
	"github.com/SukramJ/openccu-loom/internal/metrics"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/internal/north/discovery/ssdp"
	"github.com/SukramJ/openccu-loom/internal/north/projection"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/pairing"
	securitypkg "github.com/SukramJ/openccu-loom/internal/security"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmlog"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// ---------------------------------------------------------------------------
// Minimal fakes covering every optional rest.Deps facade that gates a route
// registration in internal/north/rest/router.go. None of these are ever
// invoked — chi.Walk only visits the routing tree, it never calls a
// handler — so every method body is a bare zero-value return. The point of
// wiring all of them is structural: with every dependency non-nil, every
// conditionally-mounted route in NewRouter is present in the tree, so the
// walk below sees the router's true maximal route surface.
// ---------------------------------------------------------------------------

type fakeConfigReader struct{}

func (fakeConfigReader) SanitizedConfig() handlers.ConfigSnapshot { return handlers.ConfigSnapshot{} }

type nopMinter struct{}

func (nopMinter) MintPairedToken(context.Context, string, auth.Role) (token, fingerprint string, err error) {
	return "", "", nil
}

func (nopMinter) RevokePairedToken(context.Context, string, string) error { return nil }

type fakeSBOMSource struct{}

func (fakeSBOMSource) SBOMArchive() ([]byte, bool) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`))
	_ = gz.Close()
	return buf.Bytes(), true
}

type fakeSelfPasswordService struct{}

func (fakeSelfPasswordService) ChangePassword(context.Context, string, string, string) error {
	return nil
}

type fakePreferencesService struct{}

func (fakePreferencesService) Get(context.Context, string, string) (string, error) { return "", nil }
func (fakePreferencesService) Set(context.Context, string, string, string) error   { return nil }
func (fakePreferencesService) Delete(context.Context, string, string) error        { return nil }

type fakeAreaAdmin struct{}

func (fakeAreaAdmin) GetAll(context.Context) ([]sqlite.AreaRow, error) { return nil, nil }
func (fakeAreaAdmin) Get(context.Context, string) (sqlite.AreaRow, bool, error) {
	return sqlite.AreaRow{}, false, nil
}
func (fakeAreaAdmin) Upsert(context.Context, sqlite.AreaRow) error                  { return nil }
func (fakeAreaAdmin) Delete(context.Context, string) error                          { return nil }
func (fakeAreaAdmin) ListAssignments(context.Context) ([]sqlite.RoomAreaRow, error) { return nil, nil }

func (fakeAreaAdmin) ReplaceRooms(context.Context, string, []sqlite.RoomAreaRow) error {
	return nil
}

type fakeDeviceIndex struct{}

func (fakeDeviceIndex) Devices() []*device.Device                             { return nil }
func (fakeDeviceIndex) Device(context.Context, string) (*device.Device, bool) { return nil, false }
func (fakeDeviceIndex) CentralOf(string) string                               { return "" }
func (fakeDeviceIndex) SerialSuffix(string) string                            { return "" }

func (fakeDeviceIndex) Released(context.Context, string) bool { return true }

type fakeUISchemaService struct{}

func (fakeUISchemaService) UISchema(context.Context, handlers.UISchemaRequest) (*handlers.UISchema, error) {
	return &handlers.UISchema{}, nil
}

type fakeLinksService struct{}

func (fakeLinksService) ListLinks(context.Context, string, string) ([]handlers.Link, error) {
	return nil, nil
}

func (fakeLinksService) ListAllLinks(context.Context, string, string) ([]handlers.Link, error) {
	return nil, nil
}

func (fakeLinksService) ActivateLink(context.Context, string, string, bool) error { return nil }

func (fakeLinksService) AddLink(context.Context, string, string, string, string) error { return nil }

func (fakeLinksService) SetLinkInfo(context.Context, string, string, string, string) error {
	return nil
}

func (fakeLinksService) RemoveLink(context.Context, string, string) error { return nil }

func (fakeLinksService) LinkableChannels(context.Context, string, string, string, string) ([]handlers.LinkableChannel, error) {
	return nil, nil
}

type fakeScheduleService struct{}

func (fakeScheduleService) GetClimateSchedule(context.Context, string, int) (*handlers.ClimateSchedule, error) {
	return &handlers.ClimateSchedule{}, nil
}

func (fakeScheduleService) PutClimateSchedule(context.Context, string, int, *handlers.ClimateSchedule) ([]hmapi.ClimateTimeCorrection, error) {
	return nil, nil
}

func (fakeScheduleService) SetActiveProfile(context.Context, string, int, string) error { return nil }

func (fakeScheduleService) GetClimateScheduleAuto(context.Context, string) (*handlers.ClimateSchedule, error) {
	return &handlers.ClimateSchedule{}, nil
}

func (fakeScheduleService) PutClimateScheduleAuto(context.Context, string, *handlers.ClimateSchedule) ([]hmapi.ClimateTimeCorrection, error) {
	return nil, nil
}

func (fakeScheduleService) SetActiveProfileAuto(context.Context, string, string) error { return nil }

func (fakeScheduleService) FindScheduleChannel(context.Context, string) (int, error) { return 0, nil }

func (fakeScheduleService) CopySchedule(context.Context, string, string) error { return nil }

func (fakeScheduleService) CopyClimateProfile(context.Context, string, int, string, int) error {
	return nil
}

func (fakeScheduleService) ListScheduleDevices(context.Context) ([]hmapi.ScheduleDeviceSummary, error) {
	return nil, nil
}

type fakeAuditService struct{}

func (fakeAuditService) List(int) []audit.Entry { return nil }

type fakeRecordingOverrideService struct{}

func (fakeRecordingOverrideService) Effective(context.Context, string, string, string, string) (record bool, source string, err error) {
	return true, "policy", nil
}

func (fakeRecordingOverrideService) Set(context.Context, string, string, string, string, bool, string) error {
	return nil
}

func (fakeRecordingOverrideService) Clear(context.Context, string, string, string, string, string) error {
	return nil
}

type fakeDeviceAdmin struct{}

// fakeFirmwareRefresher backs the /devices/firmware/refresh route in the
// walked router.
type fakeFirmwareRefresher struct{}

func (fakeFirmwareRefresher) RefreshFirmwareData(context.Context) error { return nil }

func (fakeDeviceAdmin) UnpairDevice(context.Context, string, bool, bool) error   { return nil }
func (fakeDeviceAdmin) RenameDevice(context.Context, string, string, bool) error { return nil }
func (fakeDeviceAdmin) RenameChannel(context.Context, string, int, string) error { return nil }
func (fakeDeviceAdmin) AcceptInboxDevice(context.Context, string, interfaces.AcceptInboxOptions) error {
	return nil
}

func (fakeDeviceAdmin) ReleaseDevice(context.Context, string) error            { return nil }
func (fakeDeviceAdmin) UpdateFirmware(context.Context, string) error           { return nil }
func (fakeDeviceAdmin) InterfaceDutyCycle(context.Context, string) (int, bool) { return 0, false }
func (fakeDeviceAdmin) SetRooms(context.Context, string, []string) error       { return nil }
func (fakeDeviceAdmin) SetFunctions(context.Context, string, []string) error   { return nil }
func (fakeDeviceAdmin) SetChannelRooms(context.Context, string, int, []string) error {
	return nil
}

func (fakeDeviceAdmin) SetChannelFunctions(context.Context, string, int, []string) error {
	return nil
}

func (fakeDeviceAdmin) RestoreDeviceConfig(context.Context, string) error { return nil }
func (fakeDeviceAdmin) ClearConfigCache(context.Context, string) error    { return nil }
func (fakeDeviceAdmin) AssignRFInterface(context.Context, string, string, bool) error {
	return nil
}

type fakeDeviceInstallMode struct{}

func (fakeDeviceInstallMode) SetInstallMode(context.Context, string, int) error { return nil }

type fakeDeviceReplacer struct{}

func (fakeDeviceReplacer) ReplaceCandidates(context.Context, string, string) ([]hmapi.ReplaceCandidate, error) {
	return nil, nil
}

func (fakeDeviceReplacer) ReplaceDevice(context.Context, string, string, string) error { return nil }

type fakeDeviceSearch struct{}

func (fakeDeviceSearch) SearchWiredDevices(context.Context, string, string) (int, error) {
	return 0, nil
}

type fakeDeviceCommunicationTest struct{}

func (fakeDeviceCommunicationTest) TestDeviceCommunication(context.Context, string) (hmapi.CommunicationTestResult, error) {
	return hmapi.CommunicationTestResult{}, nil
}

type fakeDeviceTeam struct{}

func (fakeDeviceTeam) TeamCandidates(context.Context, string, int) ([]hmapi.TeamCandidate, error) {
	return nil, nil
}

func (fakeDeviceTeam) SetChannelTeam(context.Context, string, int, string) error { return nil }

type fakeRoomFunctionAdmin struct{}

func (fakeRoomFunctionAdmin) CreateRoom(context.Context, string, string) (hub.CreatedNode, error) {
	return hub.CreatedNode{LegacyID: 1, Ref: taxonomy.Root(taxonomy.EnumRoom, "1")}, nil
}

func (fakeRoomFunctionAdmin) RenameRoom(context.Context, string, string, string) error { return nil }

func (fakeRoomFunctionAdmin) DeleteRoom(context.Context, string, string) error { return nil }

func (fakeRoomFunctionAdmin) CreateFunction(context.Context, string, string) (hub.CreatedNode, error) {
	return hub.CreatedNode{LegacyID: 1, Ref: taxonomy.Root(taxonomy.EnumFunction, "1")}, nil
}

func (fakeRoomFunctionAdmin) RenameFunction(context.Context, string, string, string) error {
	return nil
}
func (fakeRoomFunctionAdmin) DeleteFunction(context.Context, string, string) error { return nil }

type fakeRefreshDevicesService struct{}

func (fakeRefreshDevicesService) RefreshDevices(context.Context) error { return nil }

type fakeReloaderService struct{}

func (fakeReloaderService) ReloadDeviceConfig(context.Context, string) error  { return nil }
func (fakeReloaderService) ReloadChannelConfig(context.Context, string) error { return nil }

type fakeCentralLinksService struct{}

func (fakeCentralLinksService) CreateCentralLinks(context.Context, string, string) (handlers.CentralLinksReport, error) {
	return handlers.CentralLinksReport{}, nil
}

func (fakeCentralLinksService) RemoveCentralLinks(context.Context, string, string) (handlers.CentralLinksReport, error) {
	return handlers.CentralLinksReport{}, nil
}

func (fakeCentralLinksService) CentralLinksStatus(context.Context, string) (handlers.CentralLinksStatus, error) {
	return handlers.CentralLinksStatus{}, nil
}

type fakeIncidentsReader struct{}

func (fakeIncidentsReader) Incidents() []handlers.Incident { return nil }

type fakeDiagnosesReader struct{}

func (fakeDiagnosesReader) OpenDiagnoses(context.Context, string) []hmevent.Diagnosis { return nil }

// fakeDiagnosticReports keeps one report, "ccu-0011223344556677", and
// knows one central, "ccu".
type fakeDiagnosticReports struct{}

func (fakeDiagnosticReports) List(context.Context, string, string, string) ([]hmapi.DiagnosticReportHead, error) {
	return []hmapi.DiagnosticReportHead{}, nil
}

func (fakeDiagnosticReports) Get(_ context.Context, id, variant string) (hmapi.DiagnosticReport, bool, error) {
	if id != "ccu-0011223344556677" {
		return hmapi.DiagnosticReport{}, false, nil
	}
	return fakeDiagnosticReport(variant), true, nil
}

func (fakeDiagnosticReports) CutNow(_ context.Context, req *hmapi.DiagnosticReportCutRequest) (hmapi.DiagnosticReport, error) {
	if req.Central != "ccu" {
		return hmapi.DiagnosticReport{}, diagnosis.ErrUnknownCentral
	}
	return fakeDiagnosticReport(hmapi.ReportVariantFull), nil
}

func fakeDiagnosticReport(variant string) hmapi.DiagnosticReport {
	return hmapi.DiagnosticReport{
		Schema: hmapi.ReportSchemaID, ID: "ccu-0011223344556677", Kind: "ccu-reachability", Variant: variant,
		Scope: hmapi.DiagnosisScope{Central: "ccu"}, Trigger: hmapi.ReportTriggerOnDemand, Outcome: hmapi.ReportOutcomeSucceeded,
		Backend:  hmapi.ReportBackend{SystemType: "ccu", Interfaces: []hmapi.ReportInterface{}},
		Topology: hmapi.ReportTopology{Listeners: []hmapi.ReportListener{}, AdvertisedHostSource: "none", Deployment: "standalone"},
		Steps:    []hmapi.ReportStep{}, Calls: []hmapi.ReportCall{}, Log: []hmapi.ReportLogRecord{}, Findings: []hmapi.ReportFinding{},
	}
}

type fakeIncidentsClearer struct{}

func (fakeIncidentsClearer) ClearIncidents(context.Context) error { return nil }

type fakeSystemStatusReader struct{}

func (fakeSystemStatusReader) SystemStatusEntries() []handlers.SystemStatusEntry { return nil }

// fakeLogLevelsService satisfies both handlers.LogLevelsService and
// handlers.LogDefaultLevelService — the two REST facades share the
// Default() method, and *hmlog.LevelRegistry backs both in production.
type fakeLogLevelsService struct{}

func (fakeLogLevelsService) Default() slog.Level                   { return slog.LevelInfo }
func (fakeLogLevelsService) Set(string, slog.Level, time.Duration) {}
func (fakeLogLevelsService) Reset(string) bool                     { return true }
func (fakeLogLevelsService) Snapshot() []hmlog.OverrideInfo        { return nil }
func (fakeLogLevelsService) SetDefault(slog.Level)                 {}

type fakeLogFeedService struct{}

func (fakeLogFeedService) Snapshot(int, slog.Level) []hmlog.LogRecord { return nil }
func (fakeLogFeedService) Since(uint64, slog.Level) []hmlog.LogRecord { return nil }

func (fakeLogFeedService) Subscribe(slog.Level) (records <-chan hmlog.LogRecord, cancel func()) {
	ch := make(chan hmlog.LogRecord)
	close(ch)
	return ch, func() {}
}
func (fakeLogFeedService) LastSeq() uint64 { return 0 }

type fakeIntrospectService struct{}

func (fakeIntrospectService) ReliabilitySnapshot(string) []handlers.ReliabilityState { return nil }
func (fakeIntrospectService) ResolveCentral(string) (string, bool)                   { return "", false }

func (fakeIntrospectService) TapEventBus(context.Context, string, []string, func(handlers.DiagnosticsEvent)) {
}

type fakeRSSIService struct{}

func (fakeRSSIService) RSSIInfo(context.Context) (map[string]any, error) { return nil, nil }

type fakeRSSIMatrixService struct{}

func (fakeRSSIMatrixService) RSSIMatrix(context.Context) ([]interfaces.RSSIMatrixCentral, error) {
	return nil, nil
}

func (fakeRSSIMatrixService) ReceiverProposal(context.Context, int) ([]interfaces.ReceiverProposal, error) {
	return nil, nil
}

type fakeStartupCaptureService struct{}

func (fakeStartupCaptureService) Load() (diagnostics.StartupCaptureConfig, error) {
	return diagnostics.StartupCaptureConfig{}, nil
}
func (fakeStartupCaptureService) Save(diagnostics.StartupCaptureConfig) error { return nil }

type fakeCaptureService struct{}

func (fakeCaptureService) Start(diagnostics.StartOptions) (diagnostics.Summary, error) {
	return diagnostics.Summary{}, nil
}

func (fakeCaptureService) Stop(string) (diagnostics.Summary, error) {
	return diagnostics.Summary{}, nil
}
func (fakeCaptureService) List() []diagnostics.Summary { return nil }
func (fakeCaptureService) Get(string) (diagnostics.Summary, error) {
	return diagnostics.Summary{}, nil
}
func (fakeCaptureService) OpenArchive(string) ([]byte, error) { return nil, nil }

type fakeRPCRecorderService struct{}

func (fakeRPCRecorderService) Start([]string, int, bool) []handlers.RPCRecordingStatus { return nil }

func (fakeRPCRecorderService) Stop([]string) []handlers.RPCRecordingStatus { return nil }

func (fakeRPCRecorderService) Status() []handlers.RPCRecordingStatus { return nil }

func (fakeRPCRecorderService) Export(string, string) (any, bool) { return nil, false }

type fakeValuesCacheService struct{}

func (fakeValuesCacheService) DeleteAll(context.Context) error { return nil }
func (fakeValuesCacheService) DeleteDevice(context.Context, string, string, string) error {
	return nil
}

func (fakeValuesCacheService) Stats(context.Context) (handlers.ValuesCacheStats, error) {
	return handlers.ValuesCacheStats{}, nil
}

func (fakeValuesCacheService) Metrics() handlers.ValuesCacheMetrics {
	return handlers.ValuesCacheMetrics{}
}

type fakeDeviceLookup struct{}

func (fakeDeviceLookup) LocateDevice(context.Context, string) (central, address string, found bool) {
	return "", "", false
}

type fakeBackupService struct{}

func (fakeBackupService) TriggerBackup(context.Context) (string, error) { return "", nil }
func (fakeBackupService) List(context.Context) ([]handlers.BackupEntry, error) {
	return nil, nil
}
func (fakeBackupService) Stream(context.Context, string, io.Writer) error { return nil }
func (fakeBackupService) Restore(context.Context, string) (string, error) { return "", nil }
func (fakeBackupService) TriggerBackupForCentral(context.Context, string) (string, error) {
	return "", nil
}

func (fakeBackupService) BackupRun(context.Context, string) (hmapi.BackupRun, error) {
	return hmapi.BackupRun{}, nil
}
func (fakeBackupService) Prune(context.Context, string, int) error { return nil }
func (fakeBackupService) StorageInfo(context.Context) (hmapi.BackupStorageInfo, error) {
	return hmapi.BackupStorageInfo{}, nil
}
func (fakeBackupService) Delete(context.Context, string) error { return nil }

type fakeParamsetService struct{}

func (fakeParamsetService) GetParamset(context.Context, string, hmenum.ParamsetKey) (map[string]any, error) {
	return nil, nil
}

func (fakeParamsetService) PutParamset(context.Context, string, hmenum.ParamsetKey, map[string]any) (*interfaces.ParamsetWriteReport, error) {
	return nil, nil
}

func (fakeParamsetService) GetLinkParamset(context.Context, string, string) (map[string]any, error) {
	return nil, nil
}

func (fakeParamsetService) PutLinkParamset(context.Context, string, string, map[string]any) (*interfaces.ParamsetWriteReport, error) {
	return &interfaces.ParamsetWriteReport{}, nil
}

type fakeParamsetApplyService struct{}

func (fakeParamsetApplyService) ApplyTargets(context.Context, string) ([]interfaces.ParamsetApplyTarget, error) {
	return nil, nil
}

func (fakeParamsetApplyService) ApplyToChannels(context.Context, string, map[string]any, []string, bool) ([]interfaces.ParamsetApplyOutcome, error) {
	return nil, nil
}

type fakeConfigRepairService struct{}

func (fakeConfigRepairService) RepairDeviceConfig(context.Context, string, []string, bool) ([]interfaces.ConfigRepairOutcome, error) {
	return nil, nil
}

type fakeParameterDeterminer struct{}

func (fakeParameterDeterminer) DetermineParameter(context.Context, string, string, string) (any, error) {
	return nil, nil
}

// fakeHubIndex backs the hub-singleton routes (programs, sysvars,
// system/update, install-mode/interfaces, ...). h may be nil — the
// route registration in router.go depends only on the interface being
// non-nil, never on the wrapped *hub.Hub's content.
type fakeHubIndex struct{ h *hub.Hub }

func (f fakeHubIndex) Hub() *hub.Hub              { return f.h }
func (f fakeHubIndex) Hubs() []handlers.NamedHub  { return nil }
func (f fakeHubIndex) HubFor(string) *hub.Hub     { return f.h }
func (f fakeHubIndex) SerialSuffix(string) string { return "" }

type fakeSysvarRefreshService struct{}

func (fakeSysvarRefreshService) FetchSystemVariables(context.Context, string) error { return nil }

type fakeInterfaceIndex struct{}

func (fakeInterfaceIndex) Interfaces() []handlers.InterfaceState { return nil }
func (fakeInterfaceIndex) Interface(string) (handlers.InterfaceState, bool) {
	return handlers.InterfaceState{}, false
}

func (f fakeHubIndex) Released(context.Context, string) bool       { return true }
func (fakeInterfaceIndex) Reconnect(context.Context, string) error { return nil }

type fakeConfigAdminService struct{}

func (fakeConfigAdminService) Effective(context.Context) (*configstore.EffectiveResult, error) {
	return &configstore.EffectiveResult{}, nil
}

func (fakeConfigAdminService) GetSection(context.Context, configstore.Section) (sqlite.SectionRow, error) {
	return sqlite.SectionRow{}, nil
}

func (fakeConfigAdminService) PutSection(context.Context, configstore.Section, []byte, string) (sqlite.SectionRow, error) {
	return sqlite.SectionRow{}, nil
}

func (fakeConfigAdminService) DeleteSection(context.Context, configstore.Section) error { return nil }

type fakeUserAdminService struct{}

func (fakeUserAdminService) Create(context.Context, string, string, auth.Role) error { return nil }
func (fakeUserAdminService) Update(context.Context, string, sqlite.UserChange) (auth.Role, error) {
	return "", nil
}
func (fakeUserAdminService) Delete(context.Context, string) error           { return nil }
func (fakeUserAdminService) List(context.Context) ([]sqlite.UserRow, error) { return nil, nil }
func (fakeUserAdminService) Count(context.Context) (int, error)             { return 0, nil }

type fakeTokenAdminService struct{}

func (fakeTokenAdminService) Create(context.Context, sqlite.CreateInput) (sqlite.CreateResult, error) {
	return sqlite.CreateResult{}, nil
}
func (fakeTokenAdminService) Delete(context.Context, string) error            { return nil }
func (fakeTokenAdminService) List(context.Context) ([]sqlite.TokenRow, error) { return nil, nil }

type fakeCentralAdminService struct{}

func (fakeCentralAdminService) Put(context.Context, sqlite.CentralRow) error { return nil }
func (fakeCentralAdminService) Get(context.Context, string) (sqlite.CentralRow, error) {
	return sqlite.CentralRow{}, nil
}
func (fakeCentralAdminService) Delete(context.Context, string) error { return nil }
func (fakeCentralAdminService) List(context.Context) ([]sqlite.CentralRow, error) {
	return nil, nil
}

type fakeDiscoveredCentralLister struct{}

func (fakeDiscoveredCentralLister) List() []ssdp.DiscoveredCCU { return nil }

type fakeDiscoveryIgnoreStore struct{}

func (fakeDiscoveryIgnoreStore) Add(context.Context, sqlite.IgnoredCCU) error { return nil }
func (fakeDiscoveryIgnoreStore) Remove(context.Context, string) (bool, error) { return false, nil }
func (fakeDiscoveryIgnoreStore) List(context.Context) ([]sqlite.IgnoredCCU, error) {
	return nil, nil
}

func (fakeDiscoveryIgnoreStore) IgnoredSerials(context.Context) (map[string]struct{}, error) {
	return nil, nil
}

type fakeConfiguredCentralLister struct{}

func (fakeConfiguredCentralLister) List(context.Context) ([]sqlite.CentralRow, error) {
	return nil, nil
}

type fakeMQTTReloadService struct{}

func (fakeMQTTReloadService) Reload(context.Context) (time.Duration, error) { return 0, nil }

type fakeCacheResetService struct{}

func (fakeCacheResetService) Clear(context.Context, cachereset.Scope) (cachereset.Report, error) {
	return cachereset.Report{}, nil
}

// fakeAddonUpdateService backs the CCU add-on self-update routes
// (ADR 0057) in the walked router. GET is mounted unconditionally in
// router.go regardless of this field's nilness, but wiring it here
// keeps the fixture representative and covers the mount if a future
// refactor ever gates it on non-nil.
type fakeAddonUpdateService struct{}

func (fakeAddonUpdateService) Status() addonupdate.Status         { return addonupdate.Status{} }
func (fakeAddonUpdateService) Check(context.Context) error        { return nil }
func (fakeAddonUpdateService) InstallAsync(context.Context) error { return nil }

type fakeDataPointWriter struct{}

func (fakeDataPointWriter) SetValue(context.Context, string, hmenum.Parameter, any, hmenum.CommandPriority) error {
	return nil
}

type fakeCustomDPWriter struct{}

func (fakeCustomDPWriter) InvokeCustomDP(
	context.Context, string, string, string, map[string]any, hmenum.CommandPriority, string,
) error {
	return nil
}

// fullyWiredRouterDeps returns a rest.Deps with every optional facade
// populated by a no-op fake, so rest.NewRouter mounts its maximal route
// surface (every "if d.X != nil" branch taken). Handler bodies are never
// invoked by the walk in TestRESTRouterMatchesOpenAPISpec, only the routing
// tree is inspected, so correctness of the fakes' return values does not
// matter — only their presence (non-nil) does.
// mustAlarmPanel builds a minimal real alarm service on an in-memory
// database — the walk only needs the Deps field non-nil so the alarm
// routes mount; no handler body ever runs.
// mustSecurityDomain builds a Security & Safety service on an in-memory
// database so the walk covers the /security routes. Like the alarm
// stub it is never started — the walk only needs the routes mounted.
func mustSecurityDomain() handlers.SecurityDomain {
	db, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		panic(err)
	}
	svc, err := securitypkg.New(securitypkg.Deps{
		Registry: centralpkg.NewRegistry(),
		Stores: &securitypkg.Stores{
			Faults:  sqlite.NewSecurityFaultStore(db),
			Sources: sqlite.NewSecuritySourceStore(db),
			Sensors: sqlite.NewAlarmSensorStore(db),
			Zones:   sqlite.NewAlarmZoneStore(db),
		},
	})
	if err != nil {
		panic(err)
	}
	return svc
}

func mustAlarmPanel() handlers.AlarmPanel {
	db, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		panic(err)
	}
	svc, err := alarm.NewService(alarm.Deps{
		Settings: alarm.Settings{Enabled: true},
		Registry: centralpkg.NewRegistry(),
		Stores:   alarm.NewStores(db),
	})
	if err != nil {
		panic(err)
	}
	return svc
}

// fakeDeviceProjector answers every address as unknown; the walk needs
// the route mounted, not an answer.
type fakeDeviceProjector struct{}

func (fakeDeviceProjector) ProjectDevice(context.Context, string, string) (projection.Device, bool, error) {
	return projection.Device{}, false, nil
}

// fakeEditorComponent stands in for the embedded component bundle, which
// a contract-test binary does not carry.
type fakeEditorComponent struct{}

func (fakeEditorComponent) Manifest() hmapi.EditorComponentManifest {
	return hmapi.EditorComponentManifest{ModuleURL: "/app/component/editor-00.js", Hash: "00", Routes: []hmapi.EditorRoute{{Method: "GET", Prefix: "/devices"}}}
}

func fullyWiredRouterDeps() rest.Deps {
	authDeps := &handlers.AuthDeps{
		Users:    auth.NewMemoryUserStore(),
		Sessions: auth.NewSessionStore(),
		Tokens:   auth.NewMemoryTokenStore(map[string]auth.Identity{}),
	}
	return rest.Deps{
		StartedAt:               time.Now(),
		SBOM:                    fakeSBOMSource{},
		Warnings:                warnings.New(nil, nil, nil, nil),
		Pairing:                 pairing.NewManager(pairing.Config{Tokens: nopMinter{}}),
		Config:                  fakeConfigReader{},
		SelfPassword:            fakeSelfPasswordService{},
		Preferences:             fakePreferencesService{},
		Areas:                   fakeAreaAdmin{},
		Devices:                 fakeDeviceIndex{},
		Projection:              fakeDeviceProjector{},
		Taxonomy:                fakeTaxonomySource{},
		UISchema:                fakeUISchemaService{},
		Links:                   fakeLinksService{},
		Schedules:               fakeScheduleService{},
		Audit:                   fakeAuditService{},
		RecordingOverrides:      fakeRecordingOverrideService{},
		DeviceAdmin:             fakeDeviceAdmin{},
		DeviceReplacer:          fakeDeviceReplacer{},
		InstallModeSearch:       fakeDeviceSearch{},
		DeviceCommunicationTest: fakeDeviceCommunicationTest{},
		DeviceTeam:              fakeDeviceTeam{},
		FirmwareRefresher:       fakeFirmwareRefresher{},
		DeviceInstallMode:       fakeDeviceInstallMode{},
		RoomFunctionAdmin:       fakeRoomFunctionAdmin{},
		TaxonomyAdmin:           fakeTaxonomyAdmin{},
		Onboarding:              fakeOnboarding{},
		RefreshDevices:          fakeRefreshDevicesService{},
		Reloader:                fakeReloaderService{},
		CentralLinks:            fakeCentralLinksService{},
		Incidents:               fakeIncidentsReader{},
		Diagnoses:               fakeDiagnosesReader{},
		DiagnosticReports:       fakeDiagnosticReports{},
		Alarm:                   mustAlarmPanel(),
		Security:                mustSecurityDomain(),
		IncidentsAdmin:          fakeIncidentsClearer{},
		SystemStatus:            fakeSystemStatusReader{},
		LogLevels:               fakeLogLevelsService{},
		LogDefaultLevel:         fakeLogLevelsService{},
		LogFeed:                 fakeLogFeedService{},
		Introspect:              fakeIntrospectService{},
		RSSIInfo:                fakeRSSIService{},
		RSSIMatrix:              fakeRSSIMatrixService{},
		StartupCapture:          fakeStartupCaptureService{},
		EnableRestartEndpoint:   true,
		Capture:                 fakeCaptureService{},
		RPCRecorder:             fakeRPCRecorderService{},
		Metrics:                 metrics.NewRegistry(),
		ValuesCache:             fakeValuesCacheService{},
		DeviceLookup:            fakeDeviceLookup{},
		DeviceCentrals:          fakeDeviceCentrals{},
		Backup:                  fakeBackupService{},
		Paramsets:               fakeParamsetService{},
		ParamsetApply:           fakeParamsetApplyService{},
		ConfigRepair:            fakeConfigRepairService{},
		ParameterDeterminer:     fakeParameterDeterminer{},
		Hub:                     fakeHubIndex{h: hub.NewHub("test")},
		SysvarRefresh:           fakeSysvarRefreshService{},
		Interfaces:              fakeInterfaceIndex{},
		ConfigAdmin:             fakeConfigAdminService{},
		EditorComponent:         fakeEditorComponent{},
		UserAdmin:               fakeUserAdminService{},
		TokenAdmin:              fakeTokenAdminService{},
		CentralAdmin:            fakeCentralAdminService{},
		Discovery: &handlers.DiscoveryDeps{
			Discoverer: fakeDiscoveredCentralLister{},
			Ignore:     fakeDiscoveryIgnoreStore{},
			Centrals:   fakeConfiguredCentralLister{},
		},
		MQTTReload:            fakeMQTTReloadService{},
		CacheReset:            fakeCacheResetService{},
		EditSessions:          handlers.NewEditSessions(),
		WSHandler:             http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
		Auth:                  authDeps,
		OIDC:                  &handlers.OIDCDeps{},
		WebhookInboundEnabled: true,
		WebhookInboundToken:   "test-token",
		DPWriter:              fakeDataPointWriter{},
		CustomDPWriter:        fakeCustomDPWriter{},
		AddonUpdate:           fakeAddonUpdateService{},
	}
}

// ---------------------------------------------------------------------------
// The structural walk itself.
// ---------------------------------------------------------------------------

// loadOpenAPISpec loads and validates assets/openapi.yaml through kin-openapi
// so path/operation enumeration reflects the same parser the runtime
// OpenAPIValidator middleware uses (see internal/north/rest/middleware).
func loadOpenAPISpec(t *testing.T) *openapi3.T {
	t.Helper()
	_, thisFile, _, _ := runtime.Caller(0)
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	specPath := filepath.Join(repoRoot, "assets", "openapi.yaml")

	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	doc, err := loader.LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("validate spec: %v", err)
	}
	return doc
}

// routerOpenAPIExemptions lists intentional gaps between the mounted chi
// route tree and the documented OpenAPI contract. Each entry needs its own
// justification — this is not a blanket escape hatch. Keys are "METHOD path"
// (path without the /api/v1 server prefix); a bare path (no method) exempts
// every method on it.
// mountedSubtrees names the path prefixes under which the router mounts
// a handler of its own (chi Mount, which the walk sees as one catch-all
// `<prefix>/*` under every method) and the guard that holds that
// handler's route table to the spec instead — this walk cannot see inside
// a mounted http.Handler. Keyed by the first path segment with its
// slashes ("/node/").
var mountedSubtrees = map[string]string{
	"/node/": "go-fabric-ui's node page family (router.go nodeUIHandler, fabricui.Mount); " +
		"its operations are held to assets/openapi.yaml by TestNodeContractMatchesPinnedGoFabricUI",
}

// subtreeOf is the first segment of path with both slashes: "/node/status"
// and "/node/*" are both "/node/".
func subtreeOf(path string) string {
	tail := strings.TrimPrefix(path, "/")
	if i := strings.Index(tail, "/"); i >= 0 {
		return "/" + tail[:i] + "/"
	}
	return "/" + tail + "/"
}

var routerOpenAPIExemptions = map[string]string{
	// /events is mounted with chi's method-agnostic Handle (router.go:
	// `pr.Handle("/events", d.WSHandler)`), not Get, because the RFC 6455
	// upgrade handshake must not be rejected by a method-specific route
	// match. The route therefore appears in the walk under every HTTP
	// method chi knows, while the spec — correctly — documents only the
	// GET operation a WebSocket client actually issues. Every method
	// below except GET is this same, single divergence.
	"CONNECT /events": "chi Handle registers /events for every method; only GET is a real client request",
	"DELETE /events":  "chi Handle registers /events for every method; only GET is a real client request",
	"HEAD /events":    "chi Handle registers /events for every method; only GET is a real client request",
	"OPTIONS /events": "chi Handle registers /events for every method; only GET is a real client request",
	"PATCH /events":   "chi Handle registers /events for every method; only GET is a real client request",
	"POST /events":    "chi Handle registers /events for every method; only GET is a real client request",
	"PUT /events":     "chi Handle registers /events for every method; only GET is a real client request",
	"QUERY /events":   "chi Handle registers /events for every method; only GET is a real client request",
	"TRACE /events":   "chi Handle registers /events for every method; only GET is a real client request",
}

// TestRESTRouterMatchesOpenAPISpec walks the real chi router NewRouter
// assembles (every optional facade wired, so every conditionally-mounted
// route is present) and cross-checks it against assets/openapi.yaml in both
// directions:
//
//  1. every mounted /api/v1/* route has a documented operation — a coded
//     route with no spec entry would otherwise reach production invisibly
//     (TestOpenAPIDeclaresMVPEndpoints only ever checked a ~30-path
//     hand-picked subset against the router's ~150 real paths);
//  2. every documented operation resolves to a mounted route — a path
//     that only exists on paper (removed handler, typo'd router path)
//     would otherwise 404 in production while looking complete in the
//     spec, and the runtime OpenAPIValidator middleware (mounted with
//     assets/openapi.yaml in production, see
//     internal/north/rest/middleware.NewOpenAPIValidator) would reject
//     every request to it as "not found in spec" only for callers that
//     never hit that operation in a manual test.
func TestRESTRouterMatchesOpenAPISpec(t *testing.T) {
	spec := loadOpenAPISpec(t)
	router := rest.NewRouter(fullyWiredRouterDeps())

	// mounted[path][method] — path has the /api/v1 server prefix
	// stripped so it lines up with the spec's path keys directly (chi's
	// "{param}" template syntax is identical to OpenAPI's).
	mounted := map[string]map[string]bool{}
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1") {
			// SPA mount, server-rendered /about + /health + /ui bootstrap
			// surface, and the root "/" redirect are not part of the
			// OpenAPI-documented API (servers: /api/v1 in openapi.yaml).
			return nil
		}
		path := strings.TrimPrefix(route, "/api/v1")
		if path == "" {
			path = "/"
		}
		if mounted[path] == nil {
			mounted[path] = map[string]bool{}
		}
		mounted[path][method] = true
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk: %v", err)
	}

	documented := map[string]map[string]bool{}
	for path, item := range spec.Paths.Map() {
		ops := map[string]bool{}
		for method := range item.Operations() {
			ops[method] = true
		}
		documented[path] = ops
	}

	var undocumented []string
	for path, methods := range mounted {
		if _, sub := mountedSubtrees[subtreeOf(path)]; sub {
			// The catch-all of a mounted handler; its route table is
			// held to the spec by the guard the map names.
			continue
		}
		docOps, isDocumented := documented[path]
		for method := range methods {
			key := method + " " + path
			if _, exempt := routerOpenAPIExemptions[key]; exempt {
				continue
			}
			if _, exempt := routerOpenAPIExemptions[path]; exempt {
				continue
			}
			if !isDocumented {
				undocumented = append(undocumented, key+"  (path missing from openapi.yaml)")
				continue
			}
			// "*" is chi's catch-all method (used by pr.Handle, e.g. the
			// /events WebSocket upgrade route) — any documented operation
			// on the path satisfies it.
			if method == "*" {
				if len(docOps) == 0 {
					undocumented = append(undocumented, key+"  (path documented with zero operations)")
				}
				continue
			}
			if !docOps[method] {
				undocumented = append(undocumented, key+"  (operation missing from openapi.yaml)")
			}
		}
	}

	var unmounted []string
	for path, methods := range documented {
		if _, exempt := routerOpenAPIExemptions[path]; exempt {
			continue
		}
		if _, sub := mountedSubtrees[subtreeOf(path)]; sub {
			continue
		}
		mountedOps, isMounted := mounted[path]
		if !isMounted {
			unmounted = append(unmounted, path+"  (no route mounted for this path)")
			continue
		}
		for method := range methods {
			key := method + " " + path
			if _, exempt := routerOpenAPIExemptions[key]; exempt {
				continue
			}
			if mountedOps[method] || mountedOps["*"] {
				continue
			}
			unmounted = append(unmounted, key+"  (operation not mounted by NewRouter)")
		}
	}

	sort.Strings(undocumented)
	sort.Strings(unmounted)
	if len(undocumented) > 0 {
		t.Errorf("router mounts %d route(s) with no matching OpenAPI operation:\n  %s",
			len(undocumented), strings.Join(undocumented, "\n  "))
	}
	if len(unmounted) > 0 {
		t.Errorf("openapi.yaml documents %d operation(s) with no mounted router route:\n  %s",
			len(unmounted), strings.Join(unmounted, "\n  "))
	}
}

// fakeTaxonomySource serves one central with an empty taxonomy.
type fakeTaxonomySource struct{}

func (fakeTaxonomySource) Taxonomies() []handlers.CentralTaxonomy {
	return []handlers.CentralTaxonomy{{Central: "ccu-01"}}
}

// fakeTaxonomyAdmin accepts every node edit.
type fakeTaxonomyAdmin struct{}

func (fakeTaxonomyAdmin) CreateNode(context.Context, string, string, string, string) (string, error) {
	return "eg", nil
}

func (fakeTaxonomyAdmin) UpdateNode(context.Context, string, string, string, *string, *string, *int) error {
	return nil
}

func (fakeTaxonomyAdmin) DeleteNode(context.Context, string, string, string) error { return nil }

// fakeOnboarding answers every onboarding call with an empty success.
type fakeOnboarding struct{}

func (fakeOnboarding) Probe(context.Context, hmapi.CentralProbeRequest) (hmapi.CentralProbeResult, error) {
	return hmapi.CentralProbeResult{SystemType: "unknown"}, nil
}

func (fakeOnboarding) StartPairing(context.Context, hmapi.CentralPairingRequest) (hmapi.CentralPairingStarted, error) {
	return hmapi.CentralPairingStarted{PairingID: "p"}, nil
}

func (fakeOnboarding) PairingStatus(context.Context, string, time.Duration) (hmapi.CentralPairingStatus, error) {
	return hmapi.CentralPairingStatus{State: "pending"}, nil
}

func (fakeOnboarding) CancelPairing(context.Context, string) error { return nil }

func (fakeOnboarding) PairingToken(string) (token, fingerprint string, err error) { return "", "", nil }

func (fakeOnboarding) ForgetPairing(string) {}

// fakeDeviceCentrals knows every central and finds every device in it, so a
// request that names a central passes the device-route guard and reaches the
// handler the walk is about.
type fakeDeviceCentrals struct{}

func (fakeDeviceCentrals) HoldsDevice(string, string) (known, holds bool) { return true, true }
