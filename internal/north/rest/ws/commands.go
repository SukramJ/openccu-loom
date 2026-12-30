// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/httpx"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// writeCommandRoles is the single source of truth for the minimum role a
// caller must hold to invoke a role-gated WebSocket command. Any command
// absent from this map needs only an authenticated (viewer) identity — the
// same contract the REST router applies, where writes are wrapped in
// `.With(op)` / `.With(admin)`.
//
// Most entries are state-changing, but the gate follows the REST twin
// rather than the verb: a read whose payload is privileged (a credential,
// the RF matrix) or whose execution costs a CCU round-trip is listed here
// too, so the two planes cannot disagree about the same operation.
//
// Keeping the policy in one table — rather than tagging each registration
// site across the command files — makes the privilege boundary
// auditable and testable in a single place. TestWriteCommandRolesAreRegistered
// guards against typos by pinning every entry to a really-registered command,
// and the viewer-rejection tests assert the gate actually blocks writes.
var writeCommandRoles = map[string]auth.Role{
	// Admin-tier: backup + cache invalidation mirror the REST
	// `/backups` and `/admin/cache/clear` routes (both `.With(admin)`).
	// programs.delete mirrors DELETE /programs/{id} (admin-gated like
	// DELETE /devices — deletion is irreversible).
	"backup.trigger":        auth.RoleAdmin,
	"backups.trigger":       auth.RoleAdmin,
	"ccu.cache_clear":       auth.RoleAdmin,
	"device.replace":        auth.RoleAdmin,
	"device.restore_config": auth.RoleAdmin,
	"programs.delete":       auth.RoleAdmin,
	// recording.start / recording.stop mirror the admin-gated REST
	// `/diagnostics/rpc-recording` routes (both `.With(admin)`). Arming the
	// diagnostic RPC recorder changes what the daemon captures about its own
	// CCU traffic, so the socket must charge the same admin toll as REST.
	"recording.start": auth.RoleAdmin,
	"recording.stop":  auth.RoleAdmin,
	// Heating-group administration mirrors the admin-gated REST
	// POST/PUT/DELETE /groups routes: creating/editing/deleting a group
	// rewires real devices on the CCU.
	"groups.create": auth.RoleAdmin,
	"groups.update": auth.RoleAdmin,
	"groups.delete": auth.RoleAdmin,

	// Installs firmware on the CCU and reboots it, like the admin-gated
	// POST /system/update/install.
	"firmware.update": auth.RoleAdmin,

	// Operator-tier: every real device / config / schedule / link mutation.
	// The change history and the state of a backup, listed among them, need an
	// administrator.
	// Taxonomy node edits mirror the operator-gated REST node routes.
	"taxonomy.node_create":    auth.RoleOperator,
	"taxonomy.node_update":    auth.RoleOperator,
	"taxonomy.node_delete":    auth.RoleOperator,
	"alarm_messages.ack":      auth.RoleOperator,
	"alarm_messages.ack_all":  auth.RoleOperator,
	"alarm_panel.acknowledge": auth.RoleOperator,
	"alarm_panel.arm":         auth.RoleOperator,
	"alarm_panel.disarm":      auth.RoleOperator,
	"alarm_panel.silence":     auth.RoleOperator,
	"alarm_panel.silence_all": auth.RoleOperator,
	// Alarm codes are security material: every code command — including
	// the list — is operator-gated, never viewer-open.
	"alarm_panel.codes_list":              auth.RoleOperator,
	"alarm_panel.codes_create":            auth.RoleOperator,
	"alarm_panel.codes_update":            auth.RoleOperator,
	"alarm_panel.codes_delete":            auth.RoleOperator,
	"ccu.reload_channel_config":           auth.RoleOperator,
	"ccu.reload_device_config":            auth.RoleOperator,
	"cdp.invoke":                          auth.RoleOperator,
	"central.create_links":                auth.RoleOperator,
	"central.reconcile":                   auth.RoleOperator,
	"central.remove_links":                auth.RoleOperator,
	"change_history.clear":                auth.RoleAdmin,
	"change_history.list":                 auth.RoleAdmin,
	"service_messages.suppressed":         auth.RoleOperator,
	"backup.status":                       auth.RoleAdmin,
	"config.reload_channel_config":        auth.RoleOperator,
	"config.reload_device_config":         auth.RoleOperator,
	"config.session.discard":              auth.RoleOperator,
	"config.session.open":                 auth.RoleOperator,
	"config.session.redo":                 auth.RoleOperator,
	"config.session.save":                 auth.RoleOperator,
	"config.session.set":                  auth.RoleOperator,
	"config.session.undo":                 auth.RoleOperator,
	"device.install_mode":                 auth.RoleOperator,
	"device.rename":                       auth.RoleOperator,
	"device.set_team":                     auth.RoleOperator,
	"device.test":                         auth.RoleOperator,
	"device.rename_channel":               auth.RoleOperator,
	"device.set_channel_functions":        auth.RoleOperator,
	"device.set_channel_rooms":            auth.RoleOperator,
	"firmware.refresh":                    auth.RoleOperator,
	"inbox.accept":                        auth.RoleOperator,
	"addon_update.check":                  auth.RoleOperator,
	"addon_update.install":                auth.RoleOperator,
	"install_mode.disable":                auth.RoleOperator,
	"install_mode.enable":                 auth.RoleOperator,
	"install_mode.search":                 auth.RoleOperator,
	"links.activate_paramset":             auth.RoleOperator,
	"links.add":                           auth.RoleOperator,
	"links.apply_profile":                 auth.RoleOperator,
	"links.put_paramset":                  auth.RoleOperator,
	"links.remove":                        auth.RoleOperator,
	"links.set_info":                      auth.RoleOperator,
	"paramset.copy":                       auth.RoleOperator,
	"paramset.determine":                  auth.RoleOperator, // starts a calibration run on the device
	"paramset.put":                        auth.RoleOperator,
	"programs.execute":                    auth.RoleOperator,
	"schedules.active_profile.set":        auth.RoleOperator,
	"schedules.climate.copy_profile":      auth.RoleOperator,
	"schedules.climate.set":               auth.RoleOperator,
	"schedules.copy":                      auth.RoleOperator,
	"schedules.device.active_profile.set": auth.RoleOperator,
	"schedules.device.set":                auth.RoleOperator,
	"schedules.set_enabled":               auth.RoleOperator,
	"service_messages.ack":                auth.RoleOperator,
	"service_messages.ack_all":            auth.RoleOperator,
	"service_messages.disable":            auth.RoleOperator,
	"service_messages.unsuppress":         auth.RoleOperator,
	"sysvars.set":                         auth.RoleOperator,
	// sysvars.fetch reads nothing locally: it forces a fresh catalogue pull
	// from every addressed CCU, which is why POST /sysvars/fetch is
	// operator-gated. The socket has to charge the same toll or the REST
	// gate is a formality.
	"sysvars.fetch": auth.RoleOperator,

	// Not every gated command mutates. These mirror an admin-gated REST
	// read whose payload is privileged in itself: the RF matrix names every
	// device and its per-partner reception quality, which GET
	// /diagnostics/rssi refuses to anyone below admin.
	"ccu.get_rssi_info": auth.RoleAdmin,
}

// readOnlyCommands is the explicit complement of writeCommandRoles: every
// registered command that intentionally requires no more than an
// authenticated (viewer) identity. A command absent from *both* this set
// and writeCommandRoles is unclassified policy —
// TestEveryRegisteredWSCommandIsClassified
// (tests/contract/ws_command_classification_test.go) fails the build in
// that case instead of letting the command default to viewer-accessible.
//
// This pair of maps is the reverse guard against the failure mode
// writeCommandRoles alone cannot catch: a new mutating command registered
// without a writeCommandRoles entry silently falls through Dispatch's role
// gate and becomes callable by any viewer. Every new
// `router.Register(...)` call site must add its command name to exactly
// one of these two sets.
//
// Not read by Dispatch itself — writeCommandRoles alone still drives the
// runtime gate, so an entry missing here has no production effect. This
// set exists purely as the second half of the classification the contract
// test above cross-checks against the registered-command set extracted
// from commands_default.go / commands_extended.go / commands_missing.go /
// custom_data_points.go via go/ast.
//
//nolint:unused // consumed by tests/contract via go/ast source parsing, not by Go code in this package — see the comment above.
var readOnlyCommands = map[string]struct{}{
	"alarm_messages.list":         {},
	"alarm_panel.journal":         {},
	"alarm_panel.readiness":       {},
	"alarm_panel.state":           {},
	"alarm_panel.walktest_status": {},
	"alarm_panel.panels":          {},
	"calc_dp.get":                 {},
	"calc_dp.list":                {},
	"ccu.device_statistics":       {},
	"ccu.get_hub_data":            {},
	"ccu.get_signal_quality":      {},
	"ccu.throttle_stats":          {},
	"cdp.get":                     {},
	"cdp.list":                    {},
	"central.connectivity":        {},
	"central.info":                {},
	"central.links_status":        {},
	"central.system_health":       {},
	"config.session.changes":      {},
	"device.replace_candidates":   {},
	"device.team_candidates":      {},
	"devices.export_definition":   {},
	"devices.get":                 {},
	"devices.list":                {},
	"firmware.info":               {},
	"groups.list":                 {},
	"taxonomy.list":               {},
	"groups.suitable_members":     {},
	"groups.types":                {},
	"inbox.list":                  {},
	"install_mode.status":         {},
	"links.get_form_schema":       {},
	"links.get_paramset":          {},
	"links.get_profiles":          {},
	"links.linkable_channels":     {},
	"links.list":                  {},
	"links.list_all":              {},
	"paramset.description":        {},
	"paramset.form_schema":        {},
	"paramset.get":                {},
	"programs.list":               {},
	"recording.status":            {},
	"schedules.climate.get":       {},
	"schedules.device.get":        {},
	"schedules.list_devices":      {},
	"service_messages.list":       {},
	"system.commands":             {},
	"system.health":               {},
	"system.user_permissions":     {},
	"sysvars.list":                {},
	"sysvars.usage":               {},
}

// CommandHandler implements one RPC-style WebSocket command. The returned
// `data` is JSON-encoded into the response envelope under the "data" field;
// the returned error becomes a `{code, message}` payload in the "error"
// field.
type CommandHandler func(ctx context.Context, args json.RawMessage) (any, error)

// CommandError is the wire shape of a command failure. Handlers may
// return any error; the router wraps non-CommandError errors into a
// generic `internal_error` code so untyped failures still produce a
// well-formed envelope.
type CommandError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Details names the missing feature of a feature_unavailable error.
	Details *FeatureDetails `json:"details,omitempty"`
}

// FeatureDetails names the feature a feature_unavailable error is about:
// the central, the feature key, why it is unavailable, and the credential
// scope that would grant it when that is the reason.
type FeatureDetails struct {
	Central string `json:"central"`
	Key     string `json:"key"`
	Reason  string `json:"reason"`
	Scope   string `json:"scope,omitempty"`
	Addon   string `json:"addon,omitempty"`
}

// featureCommandError converts a refusal naming a missing feature into
// the feature_unavailable command error, prefixed with op.
func featureCommandError(op string, err error) (*CommandError, bool) {
	fe, ok := errors.AsType[*hmerr.FeatureUnavailableError](err)
	if !ok {
		return nil, false
	}
	return &CommandError{
		Code:    CommandErrorFeatureUnavailable,
		Message: op + err.Error(),
		Details: &FeatureDetails{Central: fe.Central, Key: string(fe.Feature), Reason: string(fe.Reason), Scope: fe.Scope, Addon: fe.Addon},
	}, true
}

// commandErr builds a handler's error from a domain failure: the
// feature_unavailable error when the failure is a refusal naming a
// missing feature, unencodable_string when a text cannot reach the CCU,
// superseded when a newer write went out instead,
// otherwise code with prefix and the error text.
func commandErr(code, prefix string, err error) *CommandError {
	if ce, ok := featureCommandError(prefix, err); ok {
		return ce
	}
	if errors.Is(err, hmerr.ErrUnencodableString) {
		code = CommandErrorUnencodableString
	}
	if errors.Is(err, hmerr.ErrSuperseded) {
		code = CommandErrorSuperseded
	}
	return NewCommandError(code, prefix+clientText(err))
}

// clientText is the text of err for the client. The address of a failed HTTP
// request stays out of it: it names the CCU and can carry a session id, which
// is not for every role a command is open to.
func clientText(err error) string {
	uerr, ok := errors.AsType[*url.Error](err)
	if !ok {
		return err.Error()
	}
	return strings.ReplaceAll(err.Error(), uerr.Error(), httpx.WithoutURL(uerr).Error())
}

// Error implements error.
func (e *CommandError) Error() string { return e.Code + ": " + e.Message }

// NewCommandError constructs a typed command error.
func NewCommandError(code, message string) *CommandError {
	return &CommandError{Code: code, Message: message}
}

// Common error codes a handler may use without inventing its own.
const (
	CommandErrorUnknownCommand = "unknown_command"
	CommandErrorBadRequest     = "bad_request"
	CommandErrorInternal       = "internal_error"
	CommandErrorUnauthorized   = "unauthorized"
	// CommandErrorForbidden is returned when a write is rejected by a
	// policy gate, e.g. the visibility gate for hidden parameters.
	CommandErrorForbidden = "forbidden"
	// CommandErrorUnencodableString is returned when a string argument
	// carries a character the CCU cannot store: the firmware's paramsets
	// are ISO-8859-1, so a rune outside that set is a client-side input
	// error, not a backend failure.
	CommandErrorUnencodableString = "unencodable_string"
	// CommandErrorSuperseded is returned when a write was not sent because
	// a newer one to the same parameter was. The CCU holds the newer value.
	CommandErrorSuperseded = "superseded"
	// CommandErrorNotImplemented is returned by registered stubs that
	// know their domain wiring has not yet landed. Distinct from
	// CommandErrorUnknownCommand (which means the router has no entry
	// for the name) and from CommandErrorInternal (which signals a
	// handler bug).
	CommandErrorNotImplemented = "not_implemented"
	// CommandErrorRateLimited is returned when a connection exceeds the
	// per-identity command rate. Clients should back off and retry.
	CommandErrorRateLimited = "rate_limited"
	// CommandErrorLocked mirrors REST's 423 Locked: a MASTER/LINK
	// paramset write was rejected because the caller does not hold the
	// per-resource edit lock. The client must open an edit session and
	// pass its token as `edit_token` before retrying.
	CommandErrorLocked = "locked"
	// CommandErrorNotFound is returned when a command's target — a
	// device, program, sysvar or other named entity — does not exist.
	// Distinct from CommandErrorInternal so a client can tell a bad id
	// apart from a genuine daemon fault instead of retrying or alerting
	// on both alike.
	CommandErrorNotFound = "not_found"
	// CommandErrorFeatureUnavailable is returned when the target central
	// does not offer the operation right now — its system lacks it, its
	// credential lacks the scope, or it is not ready. The error's details
	// name the feature and the reason.
	CommandErrorFeatureUnavailable = "feature_unavailable"
)

// classifyDomainErrorCode reports the CommandError code a domain-layer
// failure should carry. Every not-found lookup in this package phrases
// its error as "<subject> not found" (device, program, sysvar, custom/
// calculated data point, …); recognizing that phrasing here — rather
// than duplicating the check at each call site — lets a client
// distinguish a bad id (CommandErrorNotFound) from a genuine daemon
// fault (CommandErrorInternal), which the wire contract's error.code
// exists to carry.
func classifyDomainErrorCode(err error) string {
	// The device-admin domain names an unknown device by sentinel; matching
	// it directly keeps that answer independent of how the text is phrased.
	if errors.Is(err, interfaces.ErrDeviceNotFound) {
		return CommandErrorNotFound
	}
	if strings.Contains(strings.ToLower(err.Error()), "not found") {
		return CommandErrorNotFound
	}
	return CommandErrorInternal
}

// wrapDomainError classifies a domain-layer failure into a CommandError,
// prefixed with op for log correlation.
func wrapDomainError(op string, err error) *CommandError {
	return commandErr(classifyDomainErrorCode(err), op+": ", err)
}

// Router routes inbound `call` frames to a registered handler by command name
// and returns a JSON-serialisable result.
//
// The router applies the same cross-cutting boundary as the REST router:
// every Dispatch enriches its context with a
// [hmreqctx.RequestContext], times the call, and (when a logger is
// wired via [SetBoundary]) emits one `ws.command` slog record per
// outcome with the same `request_id`/`operation`/`elapsed`/
// `central_name` shape as REST. That keeps log aggregation and
// metrics queries unified across the two transports.
//
// Safe for concurrent registration and dispatch.
type Router struct {
	mu       sync.RWMutex
	handlers map[string]CommandHandler

	// boundary fields — set via [SetBoundary]; nil values disable the
	// associated cross-cutting work. Read on the hot path under no
	// lock — the daemon installs them once at boot before any client
	// connects, so no synchronisation is needed.
	logger      *slog.Logger
	centralName string

	// limiter throttles the command channel per auth identity. Set once
	// by NewRouter; the same lock-free hot-path read rule as the boundary
	// fields applies (the limiter has its own internal lock).
	limiter *commandRateLimiter
}

// NewRouter returns an empty router with no boundary wiring (no
// logger, empty central name). Tests typically use this; production
// composes via [SetBoundary] after construction.
func NewRouter() *Router {
	return &Router{
		handlers: make(map[string]CommandHandler),
		limiter:  newCommandRateLimiter(commandRatePerSec, commandRateBurst),
	}
}

// SetBoundary installs the cross-cutting boundary that every future
// [Dispatch] applies. Pass a non-nil logger to receive structured
// `ws.command` records keyed by the same fields the REST Logger
// middleware uses; pass the daemon's central name so log aggregation
// can filter by central. Both arguments are independent — passing
// `(nil, "ccu-01")` skips logging but still tags the request scope.
//
// Calling [SetBoundary] twice replaces the previous wiring. Must be
// called before clients connect; concurrent calls during dispatch
// have undefined ordering relative to in-flight calls.
func (r *Router) SetBoundary(logger *slog.Logger, centralName string) {
	if r == nil {
		return
	}
	r.logger = logger
	r.centralName = centralName
}

// Register binds fn to command. Subsequent registrations under the
// same name replace the previous handler — useful for tests.
func (r *Router) Register(command string, fn CommandHandler) {
	if r == nil || command == "" || fn == nil {
		return
	}
	r.mu.Lock()
	r.handlers[command] = fn
	r.mu.Unlock()
}

// Has reports whether a handler is registered under command.
func (r *Router) Has(command string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.handlers[command]
	return ok
}

// Commands returns the list of registered command names. Useful for
// diagnostics and the `system.commands` introspection endpoint.
func (r *Router) Commands() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.handlers))
	for name := range r.handlers {
		out = append(out, name)
	}
	return out
}

// WriteCommands returns the names of the role-gated commands. The change-log
// guard under tests/contract walks them, so a new one cannot be added without
// deciding what the change log keeps of it.
//
// loom:reachable:reason="walked by the change-log guard in tests/contract"
func WriteCommands() []string {
	return slices.Sorted(maps.Keys(writeCommandRoles))
}

// Dispatch invokes the handler bound to command and packages the
// result into a [Result]. Unknown commands surface as a CommandError
// with code [CommandErrorUnknownCommand].
//
// Cross-cutting work: the dispatch enriches ctx with a
// [hmreqctx.RequestContext] tagged `op="ws.command"`, captures the
// elapsed time, and emits one structured slog record per outcome
// when [SetBoundary] has wired a logger. The shape mirrors the REST
// Logger middleware: `command`, `status`, `elapsed`, `request_id`,
// `central_name`, plus `error_code` on failure.
func (r *Router) Dispatch(ctx context.Context, command string, args json.RawMessage) Result {
	start := time.Now()
	ctx = r.enrichContext(ctx, command, start)

	if r.limiter != nil && !r.limiter.allow(commandRateKey(ctx)) {
		res := Result{Error: NewCommandError(CommandErrorRateLimited, "command rate limit exceeded")}
		r.logOutcome(ctx, command, res, time.Since(start))
		return res
	}

	r.mu.RLock()
	fn, ok := r.handlers[command]
	r.mu.RUnlock()
	if !ok {
		res := Result{Error: NewCommandError(CommandErrorUnknownCommand, "no handler for "+command)}
		r.logOutcome(ctx, command, res, time.Since(start))
		return res
	}
	// Per-command role gate: a state-changing command listed in
	// writeCommandRoles requires the caller's identity to hold at least the
	// mapped role. This is the WebSocket counterpart to the REST router's
	// `.With(op)` / `.With(admin)` wrappers; without it a read-only viewer
	// could invoke operator/admin writes over the socket.
	if minRole, gated := writeCommandRoles[command]; gated {
		id, authed := auth.IdentityFrom(ctx)
		switch {
		case !authed || id.Subject == "":
			res := Result{Error: NewCommandError(CommandErrorUnauthorized, "authentication required for "+command)}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		case !id.HasRole(minRole):
			res := Result{Error: NewCommandError(CommandErrorForbidden, command+" requires "+string(minRole)+" role")}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
	}
	data, err := fn(ctx, args)
	if err != nil {
		if ce, ok := errors.AsType[*CommandError](err); ok {
			res := Result{Error: ce}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		if ce, ok := featureCommandError("", err); ok {
			res := Result{Error: ce}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		// Map domain-level policy rejections to structured error codes so
		// callers can branch without string-matching.
		if errors.Is(err, hmerr.ErrParameterHidden) {
			res := Result{Error: commandErr(CommandErrorForbidden, "", err)}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		if errors.Is(err, hmerr.ErrUnencodableString) {
			res := Result{Error: commandErr(CommandErrorUnencodableString, "", err)}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		if errors.Is(err, hmerr.ErrLinkParamsetNotAddressable) {
			// The literal LINK key never reaches the CCU; the caller's
			// request is malformed, not the upstream.
			res := Result{Error: commandErr(CommandErrorBadRequest, "", err)}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		if errors.Is(err, hmerr.ErrGroupMembersNotAssigned) {
			// The caller named a member the group type cannot take; the
			// request is at fault, not the daemon. The message keeps the
			// member ids so the caller learns which ones were dropped.
			res := Result{Error: commandErr(CommandErrorBadRequest, "", err)}
			r.logOutcome(ctx, command, res, time.Since(start))
			return res
		}
		// A handler that returns a raw (non-CommandError) error — most of
		// the cdp.*/calc_dp.* lookups do — still deserves the not-found vs.
		// internal-error distinction; classify it the same way
		// wrapDomainError does for handlers that pre-wrap their own errors.
		res := Result{Error: commandErr(classifyDomainErrorCode(err), "", err)}
		r.logOutcome(ctx, command, res, time.Since(start))
		return res
	}
	res := Result{Data: data}
	r.logOutcome(ctx, command, res, time.Since(start))
	return res
}

// enrichContext returns ctx with a [hmreqctx.RequestContext] installed
// under the WS-boundary tag and the connection's subject as the change
// log's actor ([audit.WithActor]): a command runs on a detached context the
// REST middleware never saw, so a change a domain records for it would carry
// no user. The request id is taken over from a caller-supplied
// RequestContext and stays empty without one.
func (r *Router) enrichContext(ctx context.Context, command string, start time.Time) context.Context {
	rid := hmreqctx.RequestIDFromContext(ctx)
	rc := hmreqctx.RequestContext{
		RequestID:   rid,
		Operation:   "ws.command:" + command,
		Surface:     hmenum.SurfaceWebSocket,
		StartedAt:   start,
		CentralName: r.centralName,
	}
	if id, ok := auth.IdentityFrom(ctx); ok && id.Subject != "" {
		if _, set := audit.ActorFrom(ctx); !set {
			ctx = audit.WithActor(ctx, audit.Actor{User: id.Subject})
		}
	}
	return hmreqctx.WithRequestContext(ctx, rc)
}

// logOutcome emits one structured slog record describing the
// dispatch result. Idempotent and cheap when no logger is wired —
// the function is a no-op in tests.
func (r *Router) logOutcome(ctx context.Context, command string, res Result, elapsed time.Duration) {
	if r.logger == nil {
		return
	}
	attrs := []slog.Attr{
		slog.String("command", command),
		slog.Duration("elapsed", elapsed),
	}
	if rid := hmreqctx.RequestIDFromContext(ctx); rid != "" {
		attrs = append(attrs, slog.String("request_id", rid))
	}
	if r.centralName != "" {
		attrs = append(attrs, slog.String("central_name", r.centralName))
	}
	if res.Error != nil {
		attrs = append(
			attrs,
			slog.String("status", "error"),
			slog.String("error_code", res.Error.Code),
		)
		r.logger.LogAttrs(ctx, slog.LevelWarn, "ws.command", attrs...)
		return
	}
	attrs = append(attrs, slog.String("status", "ok"))
	// A successful command is debug-level noise (one line per WS call);
	// the error path above stays at WARN so failures remain visible.
	r.logger.LogAttrs(ctx, slog.LevelDebug, "ws.command", attrs...)
}

// Result is the in-process representation of a command outcome before
// it is serialised into a WebSocket response frame. Exactly one of
// Data and Error is populated.
type Result struct {
	Data  any
	Error *CommandError
}

// outboundResult is the wire shape sent back for `call` frames.
type outboundResult struct {
	Op    string        `json:"op"`
	ID    string        `json:"id"`
	Data  any           `json:"data,omitempty"`
	Error *CommandError `json:"error,omitempty"`
}
