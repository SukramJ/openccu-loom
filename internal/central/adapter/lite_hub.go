// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/internal/scheduler"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// liteScopeRefreshInterval is how often an openccu-lite central re-reads
// what its token may do. A token narrowed or widened on the box shows up
// within this window without a restart.
const liteScopeRefreshInterval = 10 * time.Minute

// liteStatePageLimit is the page size of the state-store read; the box
// caps it at 5000.
const liteStatePageLimit = 5000

// liteIdentityHold bounds how long after occulited's start a serial that is
// still the host name holds the first bring-up back. The radio detection
// takes seconds as a rule, but it waits up to a minute for the route to a
// network radio module and up to 45 s for a probe that hangs (occulited
// internal/radio/detect.go).
const liteIdentityHold = 5 * time.Minute

// liteFriendlyNamePrefix precedes the host name in the friendly name of the
// box's UPnP description (occulited internal/ssdp/ssdp.go, FriendlyName).
const liteFriendlyNamePrefix = "openccu-lite - "

// liteSystemModel is the model an openccu-lite central reports.
const liteSystemModel = "openccu-lite"

// errLiteTokenRejected reports a token the box does not accept at all.
var errLiteTokenRejected = errors.New("openccu-lite: the API token is not accepted (revoked or mistyped)")

// errLiteSerialProvisional reports a box that has booted so recently that
// its serial is still the host name.
var errLiteSerialProvisional = errors.New("openccu-lite identity: the box still reports its host name as the serial; waiting for the radio detection")

// BringUpHub implements [SouthProfile]: identity, what the token may do,
// the interfaces the box runs, and the metadata mirror — loaded before the
// devices, so names, rooms and functions are stamped at ingest, then kept
// current from the change stream. There is no ReGa hub.
func (p *liteProfile) BringUpHub(ctx context.Context, in HubBringUpInput) (HubSession, error) {
	logger := in.Logger
	if logger == nil {
		logger = p.logger
	}
	unit := in.Unit
	if err := p.stampIdentity(ctx, unit); err != nil {
		return nil, err
	}
	if err := p.refreshFeatures(ctx, unit); err != nil {
		return nil, err
	}
	p.stampInterfaces(ctx, unit, logger)
	set := &liteBackendSet{}
	var logic *logicHub
	logic = newLogicHub(unit, p.cc.Name, set, hubScanOptionsFromConfig(p.cc), logger,
		func(up bool) {
			st := logicDown
			if up {
				st = logicRunning
			}
			p.setLogicState(unit, logic, st)
		})
	meta := newLiteMetadata(p, unit, logger)
	meta.logicNames = logic.setNames
	if err := meta.load(ctx); err != nil {
		return nil, err
	}
	// The session's hooks and jobs close over this generation; a re-init
	// registers them again while the old ones may still tick, so the closer
	// disarms them and only the newest generation talks to the box.
	active := new(atomic.Bool)
	active.Store(true)
	system := newLiteSystem(p, unit)
	//nolint:contextcheck // the install monitor it wires outlives this bring-up by design; its own deadline bounds it
	p.wireHubWriters(unit, system, logic)
	p.scheduleScopeRefresh(unit, active, logger)
	p.wireHubRefresh(ctx, in, set, system, logic, active, logger)
	// The stream outlives this call; the session's Close ends it.
	meta.start(context.WithoutCancel(ctx))
	return &liteHubSession{
		profile: p,
		unit:    unit,
		logger:  logger,
		set:     set,
		meta:    meta,
		system:  system,
		logic:   logic,
		close: func() {
			active.Store(false)
			meta.stop()
			logic.close()
			p.setLogicState(unit, logic, logicAbsent)
		},
	}, nil
}

// wireHubWriters installs the hub's write side: names and assignments
// through the metadata store, backups and the system update through the
// system API, system-variable values and program runs through the Logic
// add-on, and refusals with the reason for everything that needs ReGa.
func (p *liteProfile) wireHubWriters(unit *central.Unit, system *liteSystem, logic *logicHub) {
	metaWriter := &liteMetaWriter{client: p.client, unit: unit}
	metaWriter.wire()
	writer := &liteHubWriter{liteSystem: system, meta: metaWriter}
	if unit.HubModel != nil {
		unit.HubModel.SetMutator(writer)
		upd := unit.HubModel.Update
		upd.SetFirmwareUpdater(writer)
		//nolint:contextcheck // the monitor outlives the install request by design; its own deadline bounds it
		upd.SetInstallMonitor(func() { system.monitorInstall(upd) })
		unit.HubModel.ServiceMessages.SetAcknowledgers(
			liteAcknowledger{unit: unit, name: p.cc.Name, feature: hmenum.FeatureHubServiceMessagesAck, legacy: hub.ErrNoServiceMessageAcknowledger},
			liteAcknowledger{unit: unit, name: p.cc.Name, feature: hmenum.FeatureHubServiceMessagesAck, legacy: hub.ErrNoServiceMessageAcknowledger},
		)
		unit.HubModel.Messages.SetAcknowledgers(
			liteAcknowledger{unit: unit, name: p.cc.Name, feature: hmenum.FeatureHubAlarmMessages, legacy: hub.ErrNoAlarmMessageAcknowledger},
			liteAcknowledger{unit: unit, name: p.cc.Name, feature: hmenum.FeatureHubAlarmMessages, legacy: hub.ErrNoAlarmMessageAcknowledger},
		)
	}
	if unit.Hub != nil {
		unit.Hub.SetProgramExecutor(logic)
		unit.Hub.SetSysvarValueWriter(logic)
		unit.Hub.SetSysvarCreator(liteReGaRefusal{unit: unit, name: p.cc.Name})
	}
}

// scheduleScopeRefresh re-reads what the token may do every ten minutes.
func (p *liteProfile) scheduleScopeRefresh(unit *central.Unit, active *atomic.Bool, logger *slog.Logger) {
	if unit.Scheduler == nil {
		return
	}
	if err := unit.Scheduler.Add(scheduler.Job{
		Name:     "lite.scopes." + p.cc.Name,
		Interval: liteScopeRefreshInterval,
		Run: func(ctx context.Context) error {
			if !active.Load() {
				return nil
			}
			return p.refreshFeatures(ctx, unit)
		},
	}); err != nil {
		logger.Warn("lite.scopes.scheduler_add", slog.String("central", p.cc.Name), slog.String("err", err.Error()))
	}
}

// wireHubRefresh installs the hub's periodic reads and the connectivity
// probe, and reads the system-update state once now rather than at the
// refresh job's first hourly tick.
func (p *liteProfile) wireHubRefresh(ctx context.Context, in HubBringUpInput, set *liteBackendSet,
	system *liteSystem, logic *logicHub, active *atomic.Bool, logger *slog.Logger,
) {
	unit := in.Unit
	locale := ""
	if in.Cfg != nil {
		locale = in.Cfg.Locale
	}
	refresh := &liteHubRefresh{client: p.client, unit: unit, backends: set, logic: logic, catalogs: in.Deps.Catalogs, locale: locale}
	if unit.Hub != nil {
		unit.Hub.SetRefreshHooks(refresh.hooks(active.Load, system))
	}
	if unit.HubModel != nil {
		unit.HubModel.SetConnectivity(hub.NewConnectivity())
	}
	if unit.Reconciler != nil {
		unit.Reconciler.SetConnect(stampWireInterfaceIDs(liteConnectivityProbe{client: p.client}, p.cc.Name))
	}
	if err := system.refreshSystemUpdate(ctx); err != nil {
		logger.Warn("lite.system_update.initial_failed", slog.String("central", p.cc.Name), slog.String("err", err.Error()))
	}
}

// awaitFinalSerial refuses a serial the box is about to replace. The first
// serial a central resolves becomes its key anchor for good (ADR 0096), and
// a box answers with its host name until the radio detection, which runs
// beside occulited at boot, has written the board serial (occulited
// internal/ssdp/ssdp.go, Identity). The same description carries the host
// name in its friendly name, so the two being equal marks that state.
//
// A container without a radio module keeps the host name as its serial, so
// the state only counts while occulited, whose uptime the health answer
// carries, is freshly started. A central with an anchor never gets here: its
// keys do not depend on the live serial.
func (p *liteProfile) awaitFinalSerial(ctx context.Context, dev occulited.UPnPDevice) error {
	if dev.SerialNumber != strings.TrimPrefix(dev.FriendlyName, liteFriendlyNamePrefix) {
		return nil
	}
	health, err := p.client.Health(ctx)
	if err != nil {
		return fmt.Errorf("openccu-lite identity: %w", err)
	}
	if time.Duration(health.UptimeS)*time.Second < liteIdentityHold {
		return errLiteSerialProvisional
	}
	return nil
}

// stampIdentity resolves the central's identity from the box. The serial
// is a hard prerequisite, as on a CCU: it is the central-id slot of every
// hub and virtual-device routing key, and a central is held back rather
// than served with entities no client can key on. It goes through the same
// reduction SSDP discovery applies, so a discovered box and a configured
// central are recognised as the same system.
func (p *liteProfile) stampIdentity(ctx context.Context, unit *central.Unit) error {
	dev, err := p.client.UPnP(ctx)
	if err != nil {
		return fmt.Errorf("openccu-lite identity: %w", err)
	}
	serial := routingkey.CanonicalSerial(dev.SerialNumber)
	if serial == "" {
		return errors.New("openccu-lite identity: the box reports no serial number")
	}
	si := unit.SystemInformation()
	if si.KeySerial == "" {
		if err := p.awaitFinalSerial(ctx, dev); err != nil {
			return err
		}
	}
	si.Serial = serial
	si.Model = liteSystemModel
	si.URL = ccuBaseURLFor(p.cc)
	si.Hostname = dev.FriendlyName
	if health, herr := p.client.Health(ctx); herr == nil {
		si.Version = health.Release
		if si.Version == "" {
			si.Version = health.Version
		}
	}
	// The status read needs system:read; without it the friendly name
	// stands in for the hostname and the time zone stays unknown.
	if status, serr := p.client.Status(ctx); serr == nil {
		if status.Hostname != "" {
			si.Hostname = status.Hostname
		}
		si.Timezone = status.Timezone
	}
	unit.SetSystemInformation(si)
	return nil
}

// refreshFeatures reads what the token may do and publishes the feature
// set; the central publishes a change event only when it differs.
func (p *liteProfile) refreshFeatures(ctx context.Context, unit *central.Unit) error {
	state, err := p.client.AuthState(ctx)
	if err != nil {
		return fmt.Errorf("openccu-lite auth state: %w", err)
	}
	if !state.AuthOff && !state.Authenticated {
		return errLiteTokenRejected
	}
	p.publishFeatures(unit, state.Granted())
	return nil
}

// publishFeatures records the scopes the credential is granted and
// publishes the feature set they and the Logic add-on's state give.
func (p *liteProfile) publishFeatures(unit *central.Unit, granted map[string]bool) {
	p.featMu.Lock()
	p.granted = granted
	logic := p.logicState
	p.featMu.Unlock()
	unit.SetFeatures(liteFeatures(granted, logic))
}

// setLogicState follows the Logic add-on's interface of one generation:
// the hub's system variables and programs are available while it runs,
// and an attached interface that does not run says so (ADR 0097,
// point 6). A generation that goes away takes its own state with it,
// never a newer generation's. Until the scopes are known nothing is
// published; the scope read publishes with the state recorded here.
func (p *liteProfile) setLogicState(unit *central.Unit, l *logicHub, st logicAddonState) {
	p.featMu.Lock()
	switch {
	case st != logicAbsent:
		p.logicGen, p.logicState = l, st
	case p.logicGen == l:
		p.logicGen, p.logicState = nil, logicAbsent
	default:
		p.featMu.Unlock()
		return
	}
	granted, known := p.granted, p.granted != nil
	logic := p.logicState
	p.featMu.Unlock()
	if known {
		unit.SetFeatures(liteFeatures(granted, logic))
	}
}

// stampInterfaces records the interfaces the box itself reports, for the
// status page's comparison with the configured ones and for the add-on
// test of the radio-only paths. A failure is logged and not fatal.
func (p *liteProfile) stampInterfaces(ctx context.Context, unit *central.Unit, logger *slog.Logger) {
	p.readInterfaces(ctx, unit, logger)
}

// readInterfaces reads the box's interface list and records it on the
// unit, each add-on interface marked. It reports false, after logging,
// when the read fails; the unit then keeps the list it had.
func (p *liteProfile) readInterfaces(ctx context.Context, unit *central.Unit, logger *slog.Logger) ([]occulited.RPCInterface, bool) {
	ifaces, err := p.client.Interfaces(ctx)
	if err != nil {
		logger.Warn("lite.interfaces.fetch_failed", slog.String("central", p.cc.Name), slog.String("err", err.Error()))
		return nil, false
	}
	out := make([]central.CCUInterface, 0, len(ifaces))
	for _, i := range ifaces {
		out = append(out, central.CCUInterface{Type: i.Name, Address: i.Name, URL: i.URLPath, Addon: i.Addon})
	}
	unit.SetCCUInterfaces(out)
	return ifaces, true
}

// liteHubSession is one bring-up generation of an openccu-lite central.
type liteHubSession struct {
	profile *liteProfile
	unit    *central.Unit
	logger  *slog.Logger
	set     *liteBackendSet
	meta    *liteMetadata
	system  *liteSystem
	logic   *logicHub
	close   func()
}

// servesInterface implements [addonHub]: the Logic add-on's interface
// becomes the hub's system variables and programs.
func (s *liteHubSession) servesInterface(iface hmenum.Interface) bool {
	return s.logic.servesInterface(iface)
}

// ingestInterface implements [addonHub].
func (s *liteHubSession) ingestInterface(ctx context.Context, iface hmenum.Interface, backend backends.Operations) error {
	return s.logic.ingestInterface(ctx, iface, backend)
}

// interfaceState implements [addonHub].
func (s *liteHubSession) interfaceState(iface hmenum.Interface, to hmenum.ClientState) {
	s.logic.interfaceState(iface, to)
}

// Data implements [HubSession]. The pipeline reads names and assignments
// from the DeviceDetails cache the metadata mirror fills.
func (*liteHubSession) Data() HubData { return HubData{} }

// Transports implements [HubSession].
func (s *liteHubSession) Transports() InterfaceTransports {
	return &liteTransports{client: s.profile.client, backends: s.set}
}

// ValueSeeder implements [HubSession].
func (s *liteHubSession) ValueSeeder() ValueSeeder {
	return &liteValueSeeder{client: s.profile.client, unit: s.unit, centralName: s.profile.cc.Name, backends: s.set, logger: s.logger}
}

// RefreshMetadata implements [HubSession]: the mirror re-reads the store's
// snapshot.
func (s *liteHubSession) RefreshMetadata(ctx context.Context) error { return s.meta.resnapshot(ctx) }

// Restorer implements [HubSession]: the box checks an archive, then
// applies it.
func (s *liteHubSession) Restorer() BackupRestorer { return s.system }

// WireLate implements [HubSession]: the per-interface install-mode data
// points and the service-message suppressor resolve their backend at call
// time, which is a lite backend here, and a backup is downloaded from the
// box's system API.
func (s *liteHubSession) WireLate(unit *central.Unit, writer *client.ValueWriter) {
	WireServiceMessageSuppressor(unit, writer)
	WireInstallModeDPs(unit, writer)
	unit.SetCreateBackupFn(s.system.createBackup)
}

// Close implements [HubSession].
func (s *liteHubSession) Close() { s.close() }

// liteValueSeeder reads an interface's current values: the box's state
// store first (one or two calls for the datapoints it keeps), then — for a
// full seed — a VALUES read of every channel with a readable parameter the
// store did not deliver.
type liteValueSeeder struct {
	client      *occulited.Client
	unit        *central.Unit
	centralName string
	backends    *liteBackendSet
	logger      *slog.Logger
}

// SeedValues implements [ValueSeeder].
func (s *liteValueSeeder) SeedValues(ctx context.Context, iface hmenum.Interface, depth SeedDepth) (map[string]map[string]any, error) {
	out, err := s.fromStateStore(ctx, iface)
	if err != nil {
		return nil, err
	}
	if depth == SeedFull {
		s.fillFromParamsets(ctx, iface, out)
	}
	return out, nil
}

// fromStateStore pages through the box's state store. Entries restored
// from disk and not confirmed since are skipped: the box itself says they
// must not be acted on.
func (s *liteValueSeeder) fromStateStore(ctx context.Context, iface hmenum.Interface) (map[string]map[string]any, error) {
	out := make(map[string]map[string]any)
	after := ""
	for {
		page, err := s.client.State(ctx, occulited.StateQuery{Interface: string(iface), Limit: liteStatePageLimit, After: after})
		if err != nil {
			return nil, err
		}
		for _, e := range page.Entries {
			if !e.Confirmed || e.Source == "restored" {
				continue
			}
			v, ok := decodeJSONValue(e.Value)
			if !ok {
				continue
			}
			params := out[e.Address]
			if params == nil {
				params = make(map[string]any)
				out[e.Address] = params
			}
			params[e.Datapoint] = v
		}
		if page.Next == "" || page.Next == after {
			return out, nil
		}
		after = page.Next
	}
}

// fillFromParamsets reads the VALUES paramset of every channel of iface
// that has a readable parameter the state store did not deliver. A failed
// read is logged and skipped: seeding is best effort.
//
// On BidCos-RF such a read is not free. The interface process asks the
// device for its status on the air for every VALUES read of a value
// channel, however fresh its last value is, and a request that goes
// unanswered — after its retries — is the most expensive read there is
// (docs/caching.md, the openccu-lite section, names the source). The seed
// therefore leaves the value channels of a device that cannot answer alone;
// see [sparesValueChannels]. Channel 0 costs no frame and is read for every
// device.
func (s *liteValueSeeder) fillFromParamsets(ctx context.Context, iface hmenum.Interface, out map[string]map[string]any) {
	b := s.backends.get(iface)
	if b == nil {
		return
	}
	wireID := WireInterfaceID(s.centralName, iface)
	for _, dev := range s.unit.ModelRegistry.List() {
		if dev == nil || dev.InterfaceID != wireID {
			continue
		}
		spare := iface == hmenum.InterfaceBidCosRF && sparesValueChannels(dev, out)
		for _, ch := range dev.Channels() {
			if spare && ch.Address != dev.Address+":0" {
				continue
			}
			if !s.missingReadable(wireID, ch.Address, out[ch.Address]) {
				continue
			}
			values, err := b.GetParamset(ctx, ch.Address, hmenum.ParamsetKeyValues)
			if err != nil {
				s.logger.Debug("lite.seed.paramset_failed",
					slog.String("channel", ch.Address), slog.String("err", err.Error()))
				continue
			}
			params := out[ch.Address]
			if params == nil {
				params = make(map[string]any, len(values))
				out[ch.Address] = params
			}
			for k, v := range values {
				if _, have := params[k]; !have {
					params[k] = v
				}
			}
		}
	}
}

// sparesValueChannels reports whether a BidCos-RF device's value channels
// are left out of a seed, because a status request to it would go
// unanswered:
//
//   - the box reports the device unreachable (UNREACH on channel 0, as the
//     state store delivered it); or
//   - the device does not listen all the time (its receive mode is known
//     and lacks ALWAYS) — a battery device the interface process cannot
//     ask on demand.
//
// A device whose reachability or receive mode is not known is read: the
// rule spares a request that is known to fail, it does not guess. What is
// left out arrives with the device's next event.
func sparesValueChannels(dev *device.Device, state map[string]map[string]any) bool {
	if unreach, ok := state[dev.Address+":0"][string(hmenum.ParameterUnreach)].(bool); ok && unreach {
		return true
	}
	return dev.RxMode != hmenum.RxModeUndefined && dev.RxMode&hmenum.RxModeAlways == 0
}

// missingReadable reports whether the channel's VALUES description has a
// readable, non-edge-trigger parameter that have does not carry.
func (s *liteValueSeeder) missingReadable(wireID, channel string, have map[string]any) bool {
	ps, ok := s.unit.ParamsetReg.Get(hmtypes.ParseWireInterfaceID(wireID), channel, hmenum.ParamsetKeyValues)
	if !ok {
		return false
	}
	for name := range ps {
		if ps[name].Operations&hmenum.OperationsRead == 0 || hmenum.IsEdgeTriggerParameter(hmenum.Parameter(name)) {
			continue
		}
		if _, ok := have[name]; !ok {
			return true
		}
	}
	return false
}

// decodeJSONValue decodes one JSON value as the data points take it:
// booleans, float64 numbers and strings, the same shape the CCU's bulk
// value script delivers. A value that is not JSON is dropped.
func decodeJSONValue(raw json.RawMessage) (any, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var v any // wire-decoded JSON before the data point's typed coercion
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, false
	}
	return v, true
}
