// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package central

import (
	"context"
	"errors"
	"fmt"
	"time"

	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/scheduler"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// StandardJobs is the configurable bundle of background jobs every
// Unit.Start should register. Slots default to no-op when their
// callback is nil — that way callers register only the jobs whose
// dependencies are wired (e.g. Hub connectivity needs the JSON-RPC
// session to be up first).
//
// where the Python daemon ships ~13 concrete refresh tasks.
type StandardJobs struct {
	// HealthHeartbeatInterval is how often the central records a
	// heartbeat sample on the health tracker. Matches Python's
	// `HEALTH_CHECK_INTERVAL` (60 s).
	HealthHeartbeatInterval time.Duration

	// HubConnectivityRefresh runs `Hub.fetch_connectivity_data` on the
	// configured cadence. Nil disables.
	HubConnectivityRefresh  func(ctx context.Context) error
	HubConnectivityInterval time.Duration

	// BidcosInterfacesRefresh polls the CCU's listBidcosInterfaces method
	// per BidCos radio interface and refreshes the per-interface
	// duty-cycle / carrier-sense cache. Pure JSON-RPC read, no radio
	// traffic. Nil disables.
	BidcosInterfacesRefresh  func(ctx context.Context) error
	BidcosInterfacesInterval time.Duration

	// HubMetricsRefresh pulls the system-health/metrics block from the
	// CCU. Nil disables.
	HubMetricsRefresh  func(ctx context.Context) error
	HubMetricsInterval time.Duration

	// LastEventAgeRefresh observes MetricLastEventAgeSecs — seconds since
	// the most recent CCU callback across all of the central's interfaces.
	// Nil disables.
	LastEventAgeRefresh  func(ctx context.Context) error
	LastEventAgeInterval time.Duration

	// FirmwareUpdateCheck polls for available firmware. Nil disables.
	FirmwareUpdateCheck         func(ctx context.Context) error
	FirmwareUpdateCheckInterval time.Duration

	// FirmwareDeliveringCheck polls for firmware images currently being
	// transmitted to devices.
	FirmwareDeliveringCheck         func(ctx context.Context) error
	FirmwareDeliveringCheckInterval time.Duration

	// FirmwareUpdatingCheck polls for firmware updates currently
	// being applied. Mirrors `_fetch_device_firmware_update_data_in_update`.
	FirmwareUpdatingCheck         func(ctx context.Context) error
	FirmwareUpdatingCheckInterval time.Duration

	// ProgramRefresh refreshes the CCU's program list. Mirrors
	// `_refresh_program_data`.
	ProgramRefresh         func(ctx context.Context) error
	ProgramRefreshInterval time.Duration

	// SysvarRefresh refreshes the CCU's system-variable list. Mirrors
	// `_refresh_sysvar_data`.
	SysvarRefresh         func(ctx context.Context) error
	SysvarRefreshInterval time.Duration

	// InboxRefresh refreshes the CCU's inbox (devices waiting to be
	// accepted). Mirrors `_refresh_inbox_data`.
	InboxRefresh         func(ctx context.Context) error
	InboxRefreshInterval time.Duration

	// ServiceMessagesRefresh refreshes the CCU's service-messages
	// (low-battery, sticky-unreach, …). Mirrors
	// `_refresh_service_messages_data`.
	ServiceMessagesRefresh         func(ctx context.Context) error
	ServiceMessagesRefreshInterval time.Duration

	// AlarmMessagesRefresh refreshes the CCU's alarm-messages.
	// Mirrors `_refresh_alarm_messages_data`.
	AlarmMessagesRefresh         func(ctx context.Context) error
	AlarmMessagesRefreshInterval time.Duration

	// SystemUpdateRefresh polls the CCU's system-firmware update info.
	// Mirrors `_refresh_system_update_data`.
	SystemUpdateRefresh         func(ctx context.Context) error
	SystemUpdateRefreshInterval time.Duration

	// InstallModeRefresh polls the CCU's install-mode (pairing window). While
	// the HubCoordinator owns the live state, the periodic poll catches drift
	// when the CCU's install-mode has been toggled out-of-band (e.g. from the
	// CCU's Web UI). Nil disables.
	InstallModeRefresh         func(ctx context.Context) error
	InstallModeRefreshInterval time.Duration

	// RefreshClientData performs a periodic full VALUES paramset sweep by
	// re-fetching all cached data-point values from the CCU. Nil disables.
	RefreshClientData         func(ctx context.Context) error
	RefreshClientDataInterval time.Duration

	// CheckConnectionInterval controls how often the central.check_connection
	// job fires. A negative value disables the job entirely; zero falls back to
	// [defaultCheckConnectionSlot].
	CheckConnectionInterval time.Duration

	// Reconcile is the hybrid reconciliation pass that compares cached
	// connectivity / system-health against the CCU's authoritative
	// state and emits drift events on divergence. Nil disables.
	Reconcile         func(ctx context.Context) error
	ReconcileInterval time.Duration

	// ReconcileNotReady runs in Reconcile's place while the central is NOT
	// operational (a CCU outage leaves it FAILED). Reconcile itself is gated
	// on the central being operational, so without this the system_health
	// metric and the per-interface connectivity aggregate — both produced
	// only by the reconcile pass — freeze at their last live value and every
	// north-bound surface keeps showing it as current. The not-ready emitter
	// demotes them to unknown/unreachable instead. Nil leaves the old
	// behaviour (skip entirely while not operational).
	ReconcileNotReady func(ctx context.Context) error
}

// Default intervals for the background scheduler jobs.
//
// "Intervall-Konstanten dokumentieren und als
// Konfigurationsparameter exponieren — identisch zu Python."
//
// Go defaults vs. Python ScheduleTimerConfig
//
//	Go constant Go default Python field Python default Note
//	─────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────
//	defaultHealthHeartbeat 60 s (no direct Python peer) — Go-only; health tracker heartbeat
//	defaultCheckConnectionSlot 30 s  connection_checker_interval 15 s BY DESIGN: Go has BIN-RPC push — the
//	 30 s tick is a stale-callback safety
//	 net (Python doubles up on polling
//	 because it has no push channel).
//	defaultRefreshClientDataSlot 5 min periodic_refresh_interval 15 s BY DESIGN: push architecture means a
//	 full sweep is a recovery mechanism,
//	 not the primary data source; 5 min
//	 reduces CCU load without sacrificing
//	 correctness.
//	defaultProgramRefreshSlot 30 s sys_scan_interval 30 s Exact match ✓ — a hub entry added on
//	defaultSysvarRefreshSlot 30 s sys_scan_interval 30 s the CCU appears within half a minute.
//	defaultInboxRefreshSlot 5 min sys_scan_interval 30 s Go uses per-job intervals where Python
//	defaultServiceMessagesSlot 5 min sys_scan_interval 30 s reuses one shared `sys_scan_interval`;
//	defaultAlarmMessagesSlot 5 min sys_scan_interval 30 s these three stay conservative.
//	defaultHubMetrics 5 min metrics_refresh_interval 60 s Slight divergence; non-critical.
//	defaultHubConnectivity 2 min metrics_refresh_interval 60 s Python reuses metrics interval for
//	 connectivity; Go separates them.
//	defaultFirmwareCheckSlot 60 min device_firmware_check_interval 6 h Go is more eager; acceptable as the
//	 CCU call is cheap.
//	defaultFirmwareDeliverySlot 1 h device_firmware_delivering_check 1 h Exact match ✓
//	defaultFirmwareUpdatingSlot 30 s device_firmware_updating_check 5 min BY DESIGN: active firmware flash is
//	 time-sensitive; 30 s gives fast UI
//	 feedback during the update window.
//	defaultSystemUpdateSlot 60 min system_update_check_interval 4 h Go is more eager; non-critical.
//	defaultInstallModeSlot 30 s (no Python peer; Python uses events) — Go-only; polls install-mode drift.
//	defaultReconcileSlot 5 min (no Python peer) — Go-only; hybrid reconciliation pass.
//
// Override any default by setting the corresponding *Interval field on
// [StandardJobs] before calling [RegisterStandardJobs]. A zero value
// falls back to the constant; a negative value disables the job
// entirely (check_connection only).
const (
	defaultHealthHeartbeat       = 60 * time.Second
	defaultHubConnectivity       = 2 * time.Minute
	defaultBidcosInterfaces      = 60 * time.Second
	defaultHubMetrics            = 5 * time.Minute
	defaultLastEventAge          = 30 * time.Second
	defaultFirmwareCheckSlot     = 60 * time.Minute
	defaultFirmwareDeliverySlot  = 1 * time.Hour
	defaultFirmwareUpdatingSlot  = 30 * time.Second
	defaultProgramRefreshSlot    = 30 * time.Second
	defaultSysvarRefreshSlot     = 30 * time.Second
	defaultInboxRefreshSlot      = 5 * time.Minute
	defaultServiceMessagesSlot   = 5 * time.Minute
	defaultAlarmMessagesSlot     = 5 * time.Minute
	defaultSystemUpdateSlot      = 60 * time.Minute
	defaultInstallModeSlot       = 30 * time.Second
	defaultReconcileSlot         = 5 * time.Minute
	defaultRefreshClientDataSlot = 5 * time.Minute

	// defaultCheckConnectionSlot is the check_connection job cadence. The
	// per-interface connection probe (connectionCheckerInterval in
	// internal/central/adapter) already pings every 15 s and carries the
	// liveness verdict, so the job runs at half that rate.
	// See divergence table above.
	defaultCheckConnectionSlot = 30 * time.Second
)

// defaultRefreshClientData returns a default RefreshClientData implementation
// that delegates to [Unit.LoadAndRefreshDataPointData] and wraps the
// call with [hmevent.DataRefreshTriggeredEvent] / [hmevent.DataRefreshCompletedEvent]
// bookends. Returns nil when the central has no load-refresh function wired,
// so the slot stays nil-by-default and is not registered.
func defaultRefreshClientData(unit *Unit) func(ctx context.Context) error {
	if unit == nil {
		return nil
	}
	return func(ctx context.Context) error {
		const jobName = "central.refresh_client_data"
		start := timeNow()
		if unit.EventBus != nil {
			unit.EventBus.Publish(hmevent.DataRefreshTriggeredEvent{
				Base:        hmevent.NewBase(),
				CentralName: unit.cfg.Name,
				JobName:     jobName,
				Scheduled:   true,
			})
		}
		err := unit.LoadAndRefreshDataPointData(ctx)
		duration := timeNow().Sub(start).Milliseconds()
		if unit.EventBus != nil {
			completed := hmevent.DataRefreshCompletedEvent{
				Base:        hmevent.NewBase(),
				CentralName: unit.cfg.Name,
				JobName:     jobName,
				Duration:    duration,
				Success:     err == nil,
			}
			if err != nil {
				completed.ErrorMessage = err.Error()
			}
			unit.EventBus.Publish(completed)
		}
		return err
	}
}

// timeNow is a package-level alias for time.Now so tests can override it.
// Only used inside this file.
var timeNow = time.Now

// isOperational reports whether background jobs may execute for unit. Which
// lifecycle states count as operational is owned by the state machine's own
// IsOperational predicate, not by the scheduler wiring: this wrapper only adds
// the nil-safety that method cannot carry, because it locks the state
// machine's mutex and would panic on a nil receiver. Restating the state set
// here would re-create the second definition this delegation folds away.
func isOperational(unit *Unit) bool {
	if unit == nil || unit.StateMachine == nil {
		return false
	}
	return unit.StateMachine.IsOperational()
}

// hasConnectionIssue returns true when at least one registered client is not
// CONNECTED. Background non-connection-check jobs should skip their work when
// this is true to avoid producing spurious errors against a CCU that is
// currently unreachable.
func hasConnectionIssue(unit *Unit) bool {
	if unit == nil || unit.Clients == nil {
		return false
	}
	for _, entry := range unit.Clients.List() {
		if !entry.Connected() {
			return true
		}
	}
	return false
}

// gatedRun wraps fn so it only executes when the central is operational
// (see [isOperational]) AND has no connection issues. Pass
// skipOnConnectionIssue=false for connection-management jobs that must
// fire regardless of client health (e.g. check_connection itself).
func gatedRun(unit *Unit, skipOnConnectionIssue bool, fn func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if !isOperational(unit) {
			return nil
		}
		if skipOnConnectionIssue && hasConnectionIssue(unit) {
			return nil
		}
		return fn(ctx)
	}
}

// reconcileRun runs the full reconcile pass while the central is operational
// and the not-ready emitter otherwise. A plain [gatedRun] skips the whole
// pass during a CCU outage, which freezes the last system_health and
// connectivity readings on every north-bound surface as if they were current
// — the reconcile pass is their only producer. The not-ready branch keeps
// them honest (system_health → unknown, interfaces → unreachable) without
// probing a CCU that is down. A nil notReady falls back to the old
// skip-entirely behaviour.
func reconcileRun(unit *Unit, reconcile, notReady func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if !isOperational(unit) {
			if notReady != nil {
				return notReady(ctx)
			}
			return nil
		}
		return reconcile(ctx)
	}
}

// gatedRunWithDevicesCreatedGate is like [gatedRun] but adds an additional
// condition: the job only executes after at least one DeviceCreatedEvent has
// been observed (i.e. [Unit.IsDevicesCreated] returns true).
//
// This mirrors
// `central/scheduler.py` which defers hub jobs (sysvar/program/alarm
// refresh) until the device creation phase completes. Use this wrapper
// for hub-level periodic jobs when device presence is a prerequisite.
//
// When [Unit.WireDevicesCreatedGate] has not been called, this
// behaves identically to [gatedRun] (gate is a no-op).
func gatedRunWithDevicesCreatedGate(unit *Unit, skipOnConnectionIssue bool, fn func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if !isOperational(unit) {
			return nil
		}
		if skipOnConnectionIssue && hasConnectionIssue(unit) {
			return nil
		}
		if !unit.IsDevicesCreated() {
			return nil
		}
		return fn(ctx)
	}
}

// RegisterFirmwareJobs wires the three firmware polling jobs
// (central.firmware_check / firmware_delivery_check /
// firmware_updating_check) onto the central's scheduler. Exposed
// separately from [RegisterStandardJobs] because the daemon builds their
// hooks — which resolve CCU backends through the ValueWriter — after the
// standard jobs are registered, so they arrive in a second registration
// pass. Same lifecycle constraint: the scheduler must not have been
// started yet. The slow check hydrates the per-device firmware data and
// therefore runs behind the devices-created gate; the delivery/updating
// checks track CCU-side update transactions and only need the
// operational gate. Unlike [RegisterStandardJobs] this may also run
// after the scheduler started — a post-start Add launches the job
// runner immediately (same pattern as the scheduled-backup job).
func RegisterFirmwareJobs(unit *Unit, cfg StandardJobs) ([]string, error) {
	if unit == nil {
		return nil, errors.New("central: nil unit")
	}
	if unit.Scheduler == nil {
		return nil, errors.New("central: nil scheduler")
	}
	registered := make([]string, 0, 3)
	if cfg.FirmwareUpdateCheck != nil {
		interval := cfg.FirmwareUpdateCheckInterval
		if interval <= 0 {
			interval = defaultFirmwareCheckSlot
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "central.firmware_check",
			Interval: interval,
			Run:      gatedRunWithDevicesCreatedGate(unit, true, cfg.FirmwareUpdateCheck),
		}); err != nil {
			return registered, fmt.Errorf("central: register firmware job: %w", err)
		}
		registered = append(registered, "central.firmware_check")
	}
	for _, j := range []struct {
		name     string
		fn       func(context.Context) error
		interval time.Duration
		dflt     time.Duration
	}{
		{"central.firmware_delivery_check", cfg.FirmwareDeliveringCheck, cfg.FirmwareDeliveringCheckInterval, defaultFirmwareDeliverySlot},
		{"central.firmware_updating_check", cfg.FirmwareUpdatingCheck, cfg.FirmwareUpdatingCheckInterval, defaultFirmwareUpdatingSlot},
	} {
		if j.fn == nil {
			continue
		}
		interval := j.interval
		if interval <= 0 {
			interval = j.dflt
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     j.name,
			Interval: interval,
			Run:      gatedRun(unit, true, j.fn),
		}); err != nil {
			return registered, fmt.Errorf("central: register %s: %w", j.name, err)
		}
		registered = append(registered, j.name)
	}
	return registered, nil
}

// RegisterStandardJobs wires the configured jobs onto the central's
// scheduler. Returns the names of registered jobs for diagnostics. The
// scheduler must not have been started yet — same lifecycle constraint
// as [scheduler.Scheduler.Add].
func RegisterStandardJobs(unit *Unit, cfg StandardJobs) ([]string, error) { //nolint:gocognit,gocyclo,funlen // composition/wiring: long sequential setup
	if unit == nil {
		return nil, errors.New("central: nil unit")
	}
	if unit.Scheduler == nil {
		return nil, errors.New("central: nil scheduler")
	}

	registered := make([]string, 0, 4)

	// Health-heartbeat: stamps the per-central component as healthy
	// while the state machine reports Running. This complements the
	// bus-driven WireHealth path (event-triggered samples) with a
	// regular liveness signal so a silent central does not stay
	// "healthy from yesterday's event".
	hbInterval := cfg.HealthHeartbeatInterval
	if hbInterval <= 0 {
		hbInterval = defaultHealthHeartbeat
	}
	// Baseline for the scheduler liveness sample below. TotalFailures is a
	// monotonic counter, so the heartbeat compares the delta against the count
	// seen at the previous tick — only *new* failures degrade the component.
	lastSchedulerFailures := unit.Scheduler.TotalFailures()
	if err := unit.Scheduler.Add(scheduler.Job{
		Name:       "central.health_heartbeat",
		Interval:   hbInterval,
		RunOnStart: false,
		Run: func(_ context.Context) error {
			// Deliberately RUNNING-only, not the operational set the job
			// gate uses: DEGRADED means the daemon still serves traffic but
			// must report unhealthy, so this comparison must not be folded
			// onto isOperational.
			running := unit.StateMachine != nil && unit.StateMachine.State() == hmenum.CentralStateRunning
			// Zero registered clients means the central is still in its
			// gated-startup wait — the southbound bring-up only registers
			// clients once the CCU reports ready. That is a "starting" state,
			// not a failure, so keep the critical `central` component healthy
			// rather than flapping /health to 503 while a slow CCU boots. A
			// genuine outage always leaves clients registered (disconnected),
			// which still reports unhealthy below.
			startingUp := unit.Clients == nil || len(unit.Clients.List()) == 0
			unit.Health.Record("central", health.Sample{
				Healthy: running || startingUp,
				Note:    "heartbeat",
			})
			// Per-interface liveness sample. The CCU only pushes
			// ClientStateChanged when something actually changes, so
			// a happily-connected interface would otherwise let its
			// last sample age past the tracker's StaleAfter cutoff
			// (90 s by default) and decay to UNKNOWN. Emitting one
			// healthy sample per heartbeat keeps the verdict accurate
			// without piggybacking on the much-quieter event stream.
			if unit.Clients != nil {
				for _, entry := range unit.Clients.List() {
					if entry.Client == nil {
						continue
					}
					connected := entry.Client.ClientState() == hmenum.ClientStateConnected
					unit.Health.Record(entry.InterfaceID, health.Sample{
						Healthy: connected,
						Note:    "heartbeat",
					})
				}
			}
			// Scheduler liveness. A job that accrued new failures since the
			// previous heartbeat marks the `scheduler` component degraded for
			// this tick; a quiet interval restores it. The delta — not the
			// absolute monotonic count — is what reflects *recent* trouble,
			// complementing the cumulative scheduler.failures gauge.
			currentSchedulerFailures := unit.Scheduler.TotalFailures()
			unit.Health.Record("scheduler", health.Sample{
				Healthy: currentSchedulerFailures == lastSchedulerFailures,
				Note:    "heartbeat",
			})
			lastSchedulerFailures = currentSchedulerFailures
			return nil
		},
	}); err != nil {
		return registered, fmt.Errorf("central: register heartbeat job: %w", err)
	}
	registered = append(registered, "central.health_heartbeat")

	// check_connection: per-interface liveness poll. Iterates over every
	// registered client and emits [hmevent.ConnectionLostEvent] for any
	// interface whose callback channel is stale or whose client state is not
	// CONNECTED. A negative interval disables the job without error so callers
	// that want the old behaviour (pure push-only, no polling) can opt out.
	ccInterval := cfg.CheckConnectionInterval
	if ccInterval == 0 {
		ccInterval = defaultCheckConnectionSlot
	}
	if ccInterval > 0 && unit.Clients != nil {
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:       "central.check_connection",
			Interval:   ccInterval,
			RunOnStart: false,
			Run: func(ctx context.Context) error {
				centralName := unit.cfg.Name
				for _, entry := range unit.Clients.List() {
					// A supervised interface is pinged, judged and
					// recovered by its connection; this job would only
					// add a second ping and a second verdict.
					if entry.Client == nil || entry.Client.Supervised() {
						continue
					}
					// Probe the CCU on every tick so the circuit
					// breaker advances OPEN → HALF_OPEN → CLOSED on
					// its own. Without this the CB only refreshes
					// when an unrelated code path happens to call
					// `Do(...)`, so a quiet daemon can sit on a stale
					// OPEN state for minutes. The probe runs under the
					// operation id "check_connection", which is
					// deliberately NOT on the breaker's bypass list:
					// an OPEN breaker sheds it (the tick then reports
					// the interface as not alive) and the HALF_OPEN
					// window is what lets it through again. Bypassing
					// would keep the ping flowing but never drive the
					// state machine that gates every other call.
					// Probe with ping-pong tracking enabled: the periodic
					// keepalive is exactly where outbound PINGs should be
					// recorded so the matching PONG callbacks correlate and
					// drive mismatch / health-degradation detection. The
					// client gates the tracking on its own ping-pong
					// capability, so non-ping-pong backends fall through to a
					// plain probe.
					// Every MVP interface answers `ping` with a PONG on the
					// callback channel, CUxD over BIN-RPC included (verified
					// against a live CUxD; go-hmccu pings it the same way).
					// The keepalive is what keeps the callback-liveness
					// timestamp fresh on a quiet interface, and its PONG is
					// what notices a CCU that answers ping but stopped calling
					// us back: three consecutive missed PONGs — counted over
					// this job's pings and the 15 s connection probe's alike —
					// turn IsCallbackAlive false, while the freshness window
					// stays the slower fallback.
					// Exempting one interface from the ping does not spare it
					// the freshness verdict — it only guarantees the verdict
					// goes negative after callbackFreshness, permanently.
					// Drain expired ping-pong entries before the probe
					// adds another one. Nothing else called Sweep, so a
					// long outage parked the pending set near its cap:
					// permanently above the mismatch threshold, which
					// pinned the ping_pong health component DEGRADED
					// until the daemon restarted — and the mismatch
					// incidents Sweep reports were never recorded at all.
					entry.Client.SweepPingPong()

					alive := entry.Client.CheckConnectionAvailability(ctx, true)
					// Feed the verdict back into the client's own state
					// machine. Detection alone leaves a client that reached
					// CONNECTED reporting CONNECTED forever against a CCU
					// that is powered off, and every availability surface
					// north of it repeats that answer.
					entry.Client.RecordConnectivityProbe(alive)
					connected := entry.Client.ClientState() == hmenum.ClientStateConnected
					callbackAlive := entry.Client.IsCallbackAlive()
					if alive && connected && callbackAlive {
						continue
					}
					// Why the interface is down decides what an operator is
					// shown for it. A literal per branch names where the
					// probe noticed rather than what happened: rejected
					// credentials and a tripped breaker both read "network".
					// The client already classified its own last failure
					// from the transport error, so that verdict is used
					// wherever it applies.
					var reason hmenum.FailureReason
					switch {
					case !alive, !connected:
						reason = recordedClientFailureReason(entry.Client)
					default:
						// RPC works and the client is connected; the CCU has
						// simply stopped pushing. Nothing in the client's
						// error chain describes that, so the freshness
						// verdict stands on its own.
						reason = hmenum.FailureReasonTimeout
					}
					unit.EventBus.Publish(hmevent.ConnectionLostEvent{
						CentralName: centralName,
						InterfaceID: entry.InterfaceID,
						Reason:      reason,
					})
				}
				return nil
			},
		}); err != nil {
			return registered, fmt.Errorf("central: register check_connection job: %w", err)
		}
		registered = append(registered, "central.check_connection")
	}

	// All jobs below are gated: they only run while the central is
	// operational (see [isOperational]) and when there is no connection
	// issue. The connection-check job above is exempt from the
	// connection-issue gate because it is responsible for detecting
	// issues in the first place.

	if cfg.HubConnectivityRefresh != nil {
		interval := cfg.HubConnectivityInterval
		if interval <= 0 {
			interval = defaultHubConnectivity
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "hub.connectivity_refresh",
			Interval: interval,
			Run:      gatedRunWithDevicesCreatedGate(unit, true, cfg.HubConnectivityRefresh),
		}); err != nil {
			return registered, fmt.Errorf("central: register connectivity job: %w", err)
		}
		registered = append(registered, "hub.connectivity_refresh")
	}

	if cfg.BidcosInterfacesRefresh != nil {
		interval := cfg.BidcosInterfacesInterval
		if interval <= 0 {
			interval = defaultBidcosInterfaces
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "hub.bidcos_interfaces_refresh",
			Interval: interval,
			Run:      gatedRunWithDevicesCreatedGate(unit, true, cfg.BidcosInterfacesRefresh),
		}); err != nil {
			return registered, fmt.Errorf("central: register bidcos_interfaces job: %w", err)
		}
		registered = append(registered, "hub.bidcos_interfaces_refresh")
	}

	if cfg.HubMetricsRefresh != nil {
		interval := cfg.HubMetricsInterval
		if interval <= 0 {
			interval = defaultHubMetrics
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "hub.metrics_refresh",
			Interval: interval,
			Run:      gatedRunWithDevicesCreatedGate(unit, true, cfg.HubMetricsRefresh),
		}); err != nil {
			return registered, fmt.Errorf("central: register metrics job: %w", err)
		}
		registered = append(registered, "hub.metrics_refresh")
	}

	if cfg.LastEventAgeRefresh != nil {
		interval := cfg.LastEventAgeInterval
		if interval <= 0 {
			interval = defaultLastEventAge
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "hub.last_event_age_refresh",
			Interval: interval,
			Run:      gatedRunWithDevicesCreatedGate(unit, true, cfg.LastEventAgeRefresh),
		}); err != nil {
			return registered, fmt.Errorf("central: register last_event_age job: %w", err)
		}
		registered = append(registered, "hub.last_event_age_refresh")
	}

	// The three firmware jobs are registered through RegisterFirmwareJobs
	// (the daemon wires their hooks in a second pass once the ValueWriter
	// exists); delegating here keeps single-pass callers that set the
	// firmware slots working.
	fwRegistered, err := RegisterFirmwareJobs(unit, cfg)
	registered = append(registered, fwRegistered...)
	if err != nil {
		return registered, err
	}

	type extraJobSpec struct {
		name              string
		fn                func(context.Context) error
		interval          time.Duration
		dflt              time.Duration
		needsDevicesReady bool
	}
	for _, j := range []extraJobSpec{
		{"hub.program_refresh", cfg.ProgramRefresh, cfg.ProgramRefreshInterval, defaultProgramRefreshSlot, true},
		{"hub.sysvar_refresh", cfg.SysvarRefresh, cfg.SysvarRefreshInterval, defaultSysvarRefreshSlot, true},
		{"hub.inbox_refresh", cfg.InboxRefresh, cfg.InboxRefreshInterval, defaultInboxRefreshSlot, true},
		{"hub.service_messages_refresh", cfg.ServiceMessagesRefresh, cfg.ServiceMessagesRefreshInterval, defaultServiceMessagesSlot, true},
		{"hub.alarm_messages_refresh", cfg.AlarmMessagesRefresh, cfg.AlarmMessagesRefreshInterval, defaultAlarmMessagesSlot, true},
		{"hub.system_update_refresh", cfg.SystemUpdateRefresh, cfg.SystemUpdateRefreshInterval, defaultSystemUpdateSlot, true},
		{"hub.install_mode_refresh", cfg.InstallModeRefresh, cfg.InstallModeRefreshInterval, defaultInstallModeSlot, true},
	} {
		if j.fn == nil {
			continue
		}
		interval := j.interval
		if interval <= 0 {
			interval = j.dflt
		}
		// Floor an operator-set cadence. Config validation rejects anything
		// below this, so reaching the clamp means the value arrived some
		// other way (a direct StandardJobs override, a hand-edited database
		// row). Each cycle costs a ReGa script run and the interpreter is
		// single-threaded, so overlapping cycles starve the CCU's own
		// automations instead of delivering fresher data.
		if interval < config.MinHubScanInterval {
			interval = config.MinHubScanInterval
		}
		runFn := gatedRun(unit, true, j.fn)
		if j.needsDevicesReady {
			runFn = gatedRunWithDevicesCreatedGate(unit, true, j.fn)
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     j.name,
			Interval: interval,
			Run:      runFn,
		}); err != nil {
			return registered, fmt.Errorf("central: register %s: %w", j.name, err)
		}
		registered = append(registered, j.name)
	}

	// RefreshClientData: periodic full VALUES paramset sweep — re-fetches
	// all data-point values from the CCU to catch any push events that
	// Were missed.
	// (central/scheduler.py).
	//
	// Provide a default implementation when the caller leaves this
	// slot nil so that the sweep always runs even without custom wiring.
	// The default delegates to [Unit.LoadAndRefreshDataPointData]
	// and wraps it in DataRefreshTriggeredEvent / DataRefreshCompletedEvent
	// Bookends
	// (central/scheduler.py:693).
	if cfg.RefreshClientData == nil {
		cfg.RefreshClientData = defaultRefreshClientData(unit)
	}
	if cfg.RefreshClientData != nil {
		interval := cfg.RefreshClientDataInterval
		if interval <= 0 {
			interval = defaultRefreshClientDataSlot
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "central.refresh_client_data",
			Interval: interval,
			Run:      gatedRun(unit, true, cfg.RefreshClientData),
		}); err != nil {
			return registered, fmt.Errorf("central: register refresh_client_data job: %w", err)
		}
		registered = append(registered, "central.refresh_client_data")
	}

	if cfg.Reconcile != nil {
		interval := cfg.ReconcileInterval
		if interval <= 0 {
			interval = defaultReconcileSlot
		}
		if err := unit.Scheduler.Add(scheduler.Job{
			Name:     "central.reconcile",
			Interval: interval,
			Run:      reconcileRun(unit, cfg.Reconcile, cfg.ReconcileNotReady),
		}); err != nil {
			return registered, fmt.Errorf("central: register reconcile job: %w", err)
		}
		registered = append(registered, "central.reconcile")
	}

	return registered, nil
}

// recordedClientFailureReason returns the failure category the client's
// own state machine recorded for its last failed transition, which the
// transport derived from the actual error.
//
// It falls back to Network for a client that has no verdict yet: from
// the operator's side an interface that does not answer is the interface
// not being on the wire. Mirrors the fallback the boot-time bring-up
// applies for the same reason.
func recordedClientFailureReason(c *clientpkg.InterfaceClient) hmenum.FailureReason {
	if c == nil {
		return hmenum.FailureReasonNetwork
	}
	switch reason := c.FailureReason(); reason {
	case hmenum.FailureReasonUnknown, hmenum.FailureReasonNone:
		return hmenum.FailureReasonNetwork
	default:
		return reason
	}
}
