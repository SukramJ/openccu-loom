// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package warnings computes the operator-facing warning list served at
// GET /api/v1/warnings: one server-side aggregate over the daemon's
// existing diagnostic surfaces — unhealthy health components, open
// diagnoses (ADR 0098), per-central service-message backlogs and, when
// wired, pending client-pairing requests, centrals that still have to
// move to the openccu-lite system type and newer device firmware at eQ-3 —
// so the Status card renders one list instead of re-deriving each.
//
// A warning can be silenced per user for a fixed period. A silence ends
// early when its warning's condition clears, so a re-occurrence alerts
// again — silencing "MQTT broker unreachable" for a week must not
// swallow next month's outage. Expired and cleared silences are pruned
// lazily on every read; there is no background goroutine.
package warnings

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/restapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// Severity grades a warning for display ordering.
type Severity string

// Severity values, ordered.
const (
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

// Warning is one row of the operator warning list. MessageKey names the
// SPA catalogue entry that renders it; Args carries the interpolation
// values, so the daemon stays the naming authority and the client stays
// a renderer.
type Warning struct {
	ID            string            `json:"id"`
	Severity      Severity          `json:"severity"`
	Central       string            `json:"central,omitempty"`
	MessageKey    string            `json:"message_key"`
	Args          map[string]string `json:"args,omitempty"`
	Silenced      bool              `json:"silenced"`
	SilencedUntil *time.Time        `json:"silenced_until,omitempty"`
}

// HealthSource is the slice of the health tracker the aggregator reads.
type HealthSource interface {
	Snapshot() []health.Component
}

// DiagnosisSource is the open-diagnosis read (ADR 0098). A diagnosis is
// a state, not a journal entry: it warns for exactly as long as it is
// open, and a diagnosis of an interface a central no longer has is gone
// with that interface's record.
type DiagnosisSource interface {
	OpenDiagnoses(ctx context.Context, central string) []hmevent.Diagnosis
}

// HubSource yields every central's hub for the service-message counts.
type HubSource interface {
	Hubs() []restapi.NamedHub
}

// PairingSource reports how many revealed client-pairing requests wait
// for a decision — each one deserves the operator's attention right
// now, because it expires in minutes.
type PairingSource interface {
	PendingCount() int
}

// LiteMoveReason says why a central of an openccu-lite box is still
// configured as a CCU central. Each reason has its own way out, so each
// carries its own message.
type LiteMoveReason string

// The reasons a move to openccu-lite did not happen by itself.
const (
	// LiteMoveNoToken: the box minted no API token for the add-on, so the
	// daemon cannot authenticate against it.
	LiteMoveNoToken LiteMoveReason = "no_token"
	// LiteMoveAmbiguous: more than one central points at the box, and the
	// daemon does not pick one.
	LiteMoveAmbiguous LiteMoveReason = "ambiguous"
	// LiteMoveByName: only the name service says that the central's host is
	// the box, so the operator confirms the move.
	LiteMoveByName LiteMoveReason = "by_name"
	// LiteMoveFailed: the box did not answer within the onboarding window,
	// or saving the moved central failed.
	LiteMoveFailed LiteMoveReason = "failed"
)

// LiteMove is one central waiting to be moved to openccu-lite.
type LiteMove struct {
	Central string
	Reason  LiteMoveReason
}

// LiteMoveSource reports the centrals that point at this openccu-lite box
// but are still configured as CCU centrals.
type LiteMoveSource interface {
	PendingLiteMoves() []LiteMove
}

// NewFirmware is the device firmware eQ-3 publishes for the devices of one
// central that the CCU does not store yet, each as "<type> <version>".
type NewFirmware struct {
	Central  string
	Firmware []string
}

// FirmwareSource reports what the daily search at eQ-3 found; nothing while
// the operator has it switched off.
type FirmwareSource interface {
	NewDeviceFirmware(ctx context.Context) []NewFirmware
}

// SilenceStore persists per-user silences. The production implementation
// is sqlite.WarningSilenceStore.
type SilenceStore interface {
	Silences(ctx context.Context, username string) (map[string]time.Time, error)
	Set(ctx context.Context, username, warningID string, until, now time.Time) error
	Delete(ctx context.Context, username, warningID string) (removed bool, err error)
	DeleteExpired(ctx context.Context, now time.Time) error
	DeleteOtherThan(ctx context.Context, username string, activeIDs []string) error
}

// Aggregator computes the active warning set. Any nil source simply
// contributes nothing, so partial wirings (tests, reduced deployments)
// degrade to a shorter list rather than a panic.
type Aggregator struct {
	health    HealthSource
	diagnoses DiagnosisSource
	hubs      HubSource
	pairing   PairingSource
	liteMoves LiteMoveSource
	firmware  FirmwareSource
	silences  SilenceStore
}

// New wires an Aggregator.
func New(h HealthSource, diag DiagnosisSource, hubs HubSource, silences SilenceStore) *Aggregator {
	return &Aggregator{health: h, diagnoses: diag, hubs: hubs, silences: silences}
}

// WithPairing adds the client-pairing feed. A separate wither rather
// than a New parameter so the aggregator's callers grow one source at a
// time without a signature churn; the composition root chains it at
// construction, which the wiring pin drives.
func (a *Aggregator) WithPairing(p PairingSource) *Aggregator {
	a.pairing = p
	return a
}

// WithLiteMoves adds the pending moves to openccu-lite, one warning per
// central. A wither for the same reason as [Aggregator.WithPairing].
func (a *Aggregator) WithLiteMoves(s LiteMoveSource) *Aggregator {
	a.liteMoves = s
	return a
}

// WithFirmware adds the newer device firmware found at eQ-3, one warning per
// central. A wither for the same reason as [Aggregator.WithPairing].
func (a *Aggregator) WithFirmware(s FirmwareSource) *Aggregator {
	a.firmware = s
	return a
}

// Active computes the current warning set, unsilenced, in stable order
// (errors first, then by ID). ctx scopes the diagnoses to the centrals
// the caller may see; an unscoped ctx sees every central.
func (a *Aggregator) Active(ctx context.Context) []Warning {
	var out []Warning

	if a.health != nil {
		for _, c := range a.health.Snapshot() {
			switch c.Status {
			case health.StatusUnhealthy:
				out = append(out, Warning{
					ID: "health:" + c.Name, Severity: SeverityError,
					MessageKey: "warnings.health.unhealthy", Args: map[string]string{"component": c.Name},
				})
			case health.StatusDegraded:
				out = append(out, Warning{
					ID: "health:" + c.Name, Severity: SeverityWarning,
					MessageKey: "warnings.health.degraded", Args: map[string]string{"component": c.Name},
				})
			case health.StatusHealthy, health.StatusUnknown:
			}
		}
	}

	out = append(out, a.diagnosisWarnings(ctx)...)

	if a.hubs != nil {
		for _, nh := range a.hubs.Hubs() {
			if nh.Hub == nil {
				continue
			}
			if n := len(nh.Hub.ServiceMessages.List()); n > 0 {
				out = append(out, Warning{
					ID: "servicemsg:" + nh.Central, Severity: SeverityWarning, Central: nh.Central,
					MessageKey: "warnings.service_messages",
					Args:       map[string]string{"central": nh.Central, "count": strconv.Itoa(n)},
				})
			}
		}
	}

	if a.pairing != nil {
		if n := a.pairing.PendingCount(); n > 0 {
			out = append(out, Warning{
				ID: "pairing:pending", Severity: SeverityWarning,
				MessageKey: "warnings.pairing_pending",
				Args:       map[string]string{"count": strconv.Itoa(n)},
			})
		}
	}

	if a.liteMoves != nil {
		for _, m := range a.liteMoves.PendingLiteMoves() {
			out = append(out, Warning{
				ID: "lite-move:" + m.Central, Severity: SeverityWarning, Central: m.Central,
				MessageKey: "warnings.lite_move_pending." + string(m.Reason),
				Args:       map[string]string{"central": m.Central},
			})
		}
	}

	if a.firmware != nil {
		for _, n := range a.firmware.NewDeviceFirmware(ctx) {
			out = append(out, Warning{
				ID: "device-firmware:" + n.Central, Severity: SeverityWarning, Central: n.Central,
				MessageKey: "warnings.device_firmware",
				Args: map[string]string{
					"central": n.Central, "count": strconv.Itoa(len(n.Firmware)),
					"firmware": strings.Join(n.Firmware, ", "),
				},
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Severity != out[j].Severity {
			return out[i].Severity == SeverityError
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// diagnosisWarnings is one warning per open diagnosis. The warning is
// keyed by the diagnosis key, so a silence follows the condition: it
// ends when the diagnosis clears, and a re-opening alerts again.
func (a *Aggregator) diagnosisWarnings(ctx context.Context) []Warning {
	if a.diagnoses == nil {
		return nil
	}
	open := a.diagnoses.OpenDiagnoses(ctx, "")
	out := make([]Warning, 0, len(open))
	for i := range open {
		d := &open[i]
		sev := SeverityWarning
		if d.Severity == string(hmenum.IncidentSeverityError) || d.Severity == string(hmenum.IncidentSeverityCritical) {
			sev = SeverityError
		}
		args := map[string]string{"central": d.Scope.CentralName, "code": d.Code}
		if d.ReportID != "" {
			args["report_id"] = d.ReportID
		}
		out = append(out, Warning{
			ID: "diagnosis:" + d.Key, Severity: sev, Central: d.Scope.CentralName,
			MessageKey: "warnings.diagnosis",
			Args:       args,
		})
	}
	return out
}

// ForUser returns the active warnings annotated with the user's
// silences, pruning silences that expired or whose warning cleared.
func (a *Aggregator) ForUser(ctx context.Context, username string) ([]Warning, error) {
	active := a.Active(ctx)
	if a.silences == nil || username == "" {
		return active, nil
	}
	now := time.Now()
	if err := a.silences.DeleteExpired(ctx, now); err != nil {
		return nil, fmt.Errorf("warnings: prune expired silences: %w", err)
	}
	ids := make([]string, len(active))
	for i, w := range active {
		ids[i] = w.ID
	}
	if err := a.silences.DeleteOtherThan(ctx, username, ids); err != nil {
		return nil, fmt.Errorf("warnings: prune cleared silences: %w", err)
	}
	silences, err := a.silences.Silences(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("warnings: load silences: %w", err)
	}
	for i := range active {
		if until, ok := silences[active[i].ID]; ok {
			u := until
			active[i].Silenced = true
			active[i].SilencedUntil = &u
		}
	}
	return active, nil
}

// SilenceDays are the periods the API accepts, mirroring the three
// choices the UI offers.
var SilenceDays = map[int]bool{1: true, 7: true, 90: true}

// ErrUnknownWarning is returned when a silence targets an ID that is not
// currently active — silencing a warning that is not there would create
// an invisible mute that fires nobody-knows-when.
var ErrUnknownWarning = errors.New("warnings: no active warning with this id")

// ErrBadPeriod is returned for a silence period outside SilenceDays.
var ErrBadPeriod = errors.New("warnings: silence period must be 1, 7 or 90 days")

// SilenceWarning mutes one active warning for the given number of days.
func (a *Aggregator) SilenceWarning(ctx context.Context, username, warningID string, days int) error {
	if a.silences == nil {
		return errors.New("warnings: no silence store wired")
	}
	if !SilenceDays[days] {
		return ErrBadPeriod
	}
	for _, w := range a.Active(ctx) {
		if w.ID == warningID {
			now := time.Now()
			return a.silences.Set(ctx, username, warningID, now.Add(time.Duration(days)*24*time.Hour), now)
		}
	}
	return ErrUnknownWarning
}

// UnsilenceWarning removes the user's silence for one warning and reports
// whether there was one.
func (a *Aggregator) UnsilenceWarning(ctx context.Context, username, warningID string) (bool, error) {
	if a.silences == nil {
		return false, errors.New("warnings: no silence store wired")
	}
	return a.silences.Delete(ctx, username, warningID)
}
