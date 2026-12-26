// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"sukramj.dev/go-hmrpc/jsonrpc"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// valueChangeSource is the part of the hub's JSON-RPC client the system
// variable listener uses: the CCU's ValueChange long polling (ADR 0095).
type valueChangeSource interface {
	SubscribeValueChanges(ctx context.Context, opts jsonrpc.ValueChangeOptions) (jsonrpc.ValueChangeSubscription, error)
	PollValueChanges(ctx context.Context, sub jsonrpc.ValueChangeSubscription) (jsonrpc.ValueChanges, error)
	ValueChangeValues(ctx context.Context, sub jsonrpc.ValueChangeSubscription) (jsonrpc.ValueChanges, error)
	UnsubscribeValueChanges(ctx context.Context, sub jsonrpc.ValueChangeSubscription) (bool, error)
}

// sysvarListenerTiming are the listener's waits; a test shortens them.
type sysvarListenerTiming struct {
	// maxWait is the longest a poll waits on the CCU. It stays below the
	// 30 s timeout a JSON-RPC client of its own carries
	// ([jsonrpc.DefaultTimeout]), so an idle poll answers before it.
	maxWait time.Duration
	// minWait lets a poll collect the changes of a burst into one answer.
	minWait time.Duration
	// backoffMin and backoffMax bound the wait after a failure.
	backoffMin, backoffMax time.Duration
	// noFreeClient is the wait after the CCU had no client left: the 16
	// clients of ReGaHss are shared by every integration, and one frees up
	// only when its owner unsubscribes or stops polling.
	noFreeClient time.Duration
	// unknownRefreshGap bounds the full refreshes a change of an unknown
	// variable starts; the periodic refresh finds new variables anyway.
	unknownRefreshGap time.Duration
	// stopTimeout bounds the unsubscribe when the listener stops.
	stopTimeout time.Duration
}

var defaultSysvarListenerTiming = sysvarListenerTiming{
	maxWait:           20 * time.Second,
	minWait:           250 * time.Millisecond,
	backoffMin:        time.Second,
	backoffMax:        time.Minute,
	noFreeClient:      5 * time.Minute,
	unknownRefreshGap: 10 * time.Second,
	stopTimeout:       3 * time.Second,
}

// sysvarValueListener applies the CCU's pushed system variable values to
// the hub model between the periodic full refreshes, which it does not
// replace: renaming, creating and deleting a variable push nothing, so the
// refresh still carries the structure.
//
// It owns one ValueChange client on the hub's JSON-RPC session. After every
// (re)subscribe, after lost changes and after any failed poll it reads all
// values again, because a poll that failed may have consumed changes the
// CCU does not count as lost. An alarm variable's push is not applied: the
// CCU pushes its Value(), which is empty for the CCU's own alarm variables
// and is not the alarm state the hub models (AlState(), read by the
// refresh), so it starts a refresh instead.
type sysvarValueListener struct {
	central string
	src     valueChangeSource
	hub     *hub.Hub
	// refresh runs the full system variable refresh; nil disables the
	// refreshes the listener starts.
	refresh func(context.Context) error
	// probe receives what subscribing found: true once the CCU took the
	// subscription, false when it has no ValueChange methods. Nil drops it.
	probe  func(available bool)
	logger *slog.Logger
	timing sysvarListenerTiming

	cancel context.CancelFunc
	done   chan struct{}

	// Owned by the run goroutine.
	lastUnknownRefresh time.Time
	// ignored are the IDs a refresh did not turn into a hub variable
	// (excluded or internal ones): their changes start no further refresh.
	ignored map[string]struct{}
}

// startSysvarValueListener starts the listener of one hub generation; stop
// ends it. probe, when set, receives the outcome of every subscribe that
// answers whether the CCU has the methods.
func startSysvarValueListener(central string, src valueChangeSource, h *hub.Hub, refresh func(context.Context) error, probe func(available bool), logger *slog.Logger, timing sysvarListenerTiming) *sysvarValueListener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &sysvarValueListener{
		central: central,
		src:     src,
		hub:     h,
		refresh: refresh,
		probe:   probe,
		logger:  logger.With(slog.String("central", central)),
		timing:  timing,
		cancel:  cancel,
		done:    make(chan struct{}),
		ignored: map[string]struct{}{},
	}
	go l.run(ctx)
	return l
}

// stop ends the listener and waits until it has unsubscribed its client,
// so the caller can end the session afterwards.
func (l *sysvarValueListener) stop() {
	l.cancel()
	<-l.done
}

func (l *sysvarValueListener) run(ctx context.Context) {
	defer close(l.done)
	backoff := l.timing.backoffMin
	warnedNoFree := false
	activeLogged := false
	for ctx.Err() == nil {
		sub, err := l.src.SubscribeValueChanges(ctx, jsonrpc.ValueChangeOptions{
			MaxWait: l.timing.maxWait,
			MinWait: l.timing.minWait,
		})
		var rpcErr *jsonrpc.Error
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return
		case errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound:
			l.logger.Info("hub.sysvar_value_change.unavailable",
				slog.String("reason", "the CCU has no ValueChange methods; system variables follow the periodic refresh"))
			l.reportProbe(false)
			return
		case errors.Is(err, jsonrpc.ErrValueChangeNoFreeClient):
			if !warnedNoFree {
				l.logger.Warn("hub.sysvar_value_change.no_free_client",
					slog.Duration("retry_in", l.timing.noFreeClient))
				warnedNoFree = true
			}
			if !sleepCtx(ctx, l.timing.noFreeClient) {
				return
			}
			continue
		default:
			l.logger.Warn("hub.sysvar_value_change.subscribe", slog.String("err", err.Error()))
			if !sleepCtx(ctx, backoff) {
				return
			}
			backoff = min(2*backoff, l.timing.backoffMax)
			continue
		}
		warnedNoFree = false
		l.reportProbe(true)
		if !activeLogged {
			l.logger.Info("hub.sysvar_value_change.active", slog.Duration("max_wait", sub.MaxWait))
			activeLogged = true
		}

		polled, err := l.serve(ctx, sub)
		if !errors.Is(err, jsonrpc.ErrValueChangeUnknownClient) {
			l.unsubscribe(ctx, sub)
		}
		if ctx.Err() != nil {
			return
		}
		if polled {
			backoff = l.timing.backoffMin
		}
		if errors.Is(err, jsonrpc.ErrValueChangeUnknownClient) {
			// The CCU dropped the client (a new session, a ReGaHss restart,
			// an expiry): subscribe again at once.
			l.logger.Info("hub.sysvar_value_change.resubscribe", slog.String("err", err.Error()))
			continue
		}
		l.logger.Warn("hub.sysvar_value_change.poll", slog.String("err", err.Error()))
		if !sleepCtx(ctx, backoff) {
			return
		}
		backoff = min(2*backoff, l.timing.backoffMax)
	}
}

func (l *sysvarValueListener) reportProbe(available bool) {
	if l.probe != nil {
		l.probe(available)
	}
}

// serve reads all values, then polls until a poll fails. polled reports
// whether at least one poll answered.
func (l *sysvarValueListener) serve(ctx context.Context, sub jsonrpc.ValueChangeSubscription) (polled bool, err error) {
	if err := l.resync(ctx, sub); err != nil {
		return false, err
	}
	for {
		changes, err := l.src.PollValueChanges(ctx, sub)
		if err != nil {
			return polled, err
		}
		polled = true
		l.apply(ctx, changes.Changes, time.Now())
		if changes.Lost > 0 {
			l.logger.Info("hub.sysvar_value_change.lost", slog.Int("lost", changes.Lost))
			if err := l.resync(ctx, sub); err != nil {
				return polled, err
			}
		}
	}
}

// resync applies the current value of every subscribed variable.
func (l *sysvarValueListener) resync(ctx context.Context, sub jsonrpc.ValueChangeSubscription) error {
	observedAt := time.Now()
	values, err := l.src.ValueChangeValues(ctx, sub)
	if err != nil {
		return err
	}
	l.apply(ctx, values.Changes, observedAt)
	return nil
}

// apply records each change on its hub variable as observed at
// observedAt; see [hub.Sysvar.OnValueObserved] for why a refresh that
// started earlier does not undo it.
func (l *sysvarValueListener) apply(ctx context.Context, changes []jsonrpc.ValueChange, observedAt time.Time) {
	if len(changes) == 0 {
		return
	}
	byID := l.sysvarsByID()
	alarm := false
	var unknown []string
	for _, ch := range changes {
		sv, ok := byID[ch.ID]
		if !ok {
			if _, skip := l.ignored[ch.ID]; !skip {
				unknown = append(unknown, ch.ID)
			}
			continue
		}
		vt := sv.Meta().ValueType
		if vt == hmenum.HubValueTypeAlarm {
			alarm = true
			continue
		}
		pv, ok := parseSysvarValue(vt, ch.Value)
		if !ok {
			l.logger.Debug("hub.sysvar_value_change.unparsed",
				slog.String("id", ch.ID), slog.String("value", string(ch.Value)))
			continue
		}
		sv.OnValueObserved(pv, observedAt)
	}
	switch {
	case alarm:
		l.runRefresh(ctx, "alarm")
	case len(unknown) > 0 && time.Since(l.lastUnknownRefresh) >= l.timing.unknownRefreshGap:
		l.lastUnknownRefresh = time.Now()
		l.runRefresh(ctx, "unknown_variable")
	default:
		return
	}
	if len(unknown) == 0 {
		return
	}
	after := l.sysvarsByID()
	for _, id := range unknown {
		if _, ok := after[id]; !ok {
			l.ignored[id] = struct{}{}
		}
	}
}

func (l *sysvarValueListener) runRefresh(ctx context.Context, reason string) {
	if l.refresh == nil {
		return
	}
	if err := l.refresh(ctx); err != nil && ctx.Err() == nil {
		l.logger.Warn("hub.sysvar_value_change.refresh",
			slog.String("reason", reason), slog.String("err", err.Error()))
	}
}

// sysvarsByID indexes the hub's variables by the CCU's object ID.
func (l *sysvarValueListener) sysvarsByID() map[string]*hub.Sysvar {
	all := l.hub.Sysvars()
	byID := make(map[string]*hub.Sysvar, len(all))
	for _, sv := range all {
		if vid := sv.Meta().Vid; vid > 0 {
			byID[strconv.Itoa(vid)] = sv
		}
	}
	return byID
}

// unsubscribe frees the client on the CCU, one of 16 shared by every
// integration. It runs detached, as the listener may be stopping.
func (l *sysvarValueListener) unsubscribe(ctx context.Context, sub jsonrpc.ValueChangeSubscription) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), l.timing.stopTimeout)
	defer cancel()
	if _, err := l.src.UnsubscribeValueChanges(uctx, sub); err != nil && !errors.Is(err, jsonrpc.ErrValueChangeUnknownClient) {
		l.logger.Debug("hub.sysvar_value_change.unsubscribe", slog.String("err", err.Error()))
	}
}

// sleepCtx waits d and reports false when ctx ended first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
