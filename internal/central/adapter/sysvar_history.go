// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// sysvarHistory is the [hub.SysvarHistory] of one central over the
// sysvar_values table. It reads the table once, when a connection
// generation starts, and answers recalls from memory; every store rewrites
// both the table and the memory, so a hub bring-up that is retried within
// the generation recalls what the last scan stored.
type sysvarHistory struct {
	store   *sqlite.SysvarValuesStore
	central string

	mu      sync.RWMutex
	records map[string]hub.SysvarRecord
}

// newSysvarHistory loads the stored records of one central. A read failure
// starts with an empty history: the variables are then stamped by their
// first observation, as on a first boot.
func newSysvarHistory(ctx context.Context, store *sqlite.SysvarValuesStore, centralName string) (*sysvarHistory, error) {
	h := &sysvarHistory{store: store, central: centralName, records: map[string]hub.SysvarRecord{}}
	rows, err := store.Load(ctx, centralName)
	if err != nil {
		return h, err
	}
	for key, r := range rows {
		v, ok := decodeSysvarValue(r.ValueKind, r.ValueJSON)
		if !ok {
			continue
		}
		h.records[key] = hub.SysvarRecord{Value: v, LastSeenAt: r.LastSeenAt, LastChangedAt: r.LastChangedAt}
	}
	return h, nil
}

// Recall implements [hub.SysvarHistory].
func (h *sysvarHistory) Recall(key string) (hub.SysvarRecord, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	r, ok := h.records[key]
	return r, ok
}

// Store implements [hub.SysvarHistory].
func (h *sysvarHistory) Store(ctx context.Context, records map[string]hub.SysvarRecord) error {
	rows := make([]sqlite.SysvarValueRow, 0, len(records))
	for key, r := range records {
		kind, raw, ok := encodeSysvarValue(r.Value)
		if !ok {
			continue
		}
		rows = append(rows, sqlite.SysvarValueRow{
			Key: key, ValueKind: kind, ValueJSON: raw,
			LastSeenAt: r.LastSeenAt, LastChangedAt: r.LastChangedAt,
		})
	}
	h.mu.Lock()
	h.records = maps.Clone(records)
	h.mu.Unlock()
	if err := h.store.Replace(ctx, h.central, rows); err != nil {
		return fmt.Errorf("sysvar history %s: %w", h.central, err)
	}
	return nil
}

// encodeSysvarValue writes a value as its kind token and the JSON of
// [hmtypes.ParamValue.Unwrap]. The kind is stored because the JSON alone
// does not round-trip: [hmtypes.NewParamValue] folds a whole float into an
// int.
func encodeSysvarValue(v hmtypes.ParamValue) (kind, raw string, ok bool) {
	b, err := json.Marshal(v.Unwrap())
	if err != nil {
		return "", "", false
	}
	return v.Kind.String(), string(b), true
}

// decodeSysvarValue is the inverse of [encodeSysvarValue]; ok is false for
// a row it cannot read, which is then not recalled.
func decodeSysvarValue(kind, raw string) (hmtypes.ParamValue, bool) {
	data := []byte(raw)
	switch kind {
	case hmtypes.ValueKindNone.String():
		return hmtypes.NoneValue(), true
	case hmtypes.ValueKindBool.String():
		var b bool
		if json.Unmarshal(data, &b) != nil {
			return hmtypes.ParamValue{}, false
		}
		return hmtypes.BoolValue(b), true
	case hmtypes.ValueKindInt.String():
		var i int
		if json.Unmarshal(data, &i) != nil {
			return hmtypes.ParamValue{}, false
		}
		return hmtypes.IntValue(i), true
	case hmtypes.ValueKindFloat.String():
		var f float64
		if json.Unmarshal(data, &f) != nil {
			return hmtypes.ParamValue{}, false
		}
		return hmtypes.FloatValue(f), true
	case hmtypes.ValueKindString.String():
		var str string
		if json.Unmarshal(data, &str) != nil {
			return hmtypes.ParamValue{}, false
		}
		return hmtypes.StringValue(str), true
	case hmtypes.ValueKindList.String():
		var l []string
		if json.Unmarshal(data, &l) != nil {
			return hmtypes.ParamValue{}, false
		}
		return hmtypes.ListValue(l), true
	}
	return hmtypes.ParamValue{}, false
}

// installSysvarHistory puts a [hub.SysvarHistory] over deps.SysvarValues
// on the central's hub model, or removes it when the central is excluded
// from the values cache. A connection generation calls it before the hub
// loads, so the first scan already recalls.
func installSysvarHistory(ctx context.Context, unit *central.Unit, deps WireDeps, centralName string, logger *slog.Logger) {
	if unit == nil || unit.HubModel == nil {
		return
	}
	if !sysvarHistoryEnabled(deps, centralName) {
		unit.HubModel.SetSysvarHistory(nil)
		return
	}
	hist, err := newSysvarHistory(ctx, deps.SysvarValues, centralName)
	if err != nil && logger != nil {
		logger.Warn("hub.sysvars.history_load", slog.String("central", centralName), slog.String("err", err.Error()))
	}
	unit.HubModel.SetSysvarHistory(hist)
}

// sysvarHistoryEnabled reports whether the central's system-variable
// records are kept across restarts: a store is wired and the values cache
// is not switched off for the central.
func sysvarHistoryEnabled(deps WireDeps, centralName string) bool {
	return deps.SysvarValues != nil && (deps.ValuesCacheCentralFilter == nil || deps.ValuesCacheCentralFilter(centralName))
}

// sysvarStoreTimeout bounds the store a generation teardown makes; the
// teardown runs with no caller context, on shutdown among others.
const sysvarStoreTimeout = 5 * time.Second

// storeSysvarHistory stores the hub's system-variable records through the
// installed history, if any.
func storeSysvarHistory(unit *central.Unit, centralName string, logger *slog.Logger) {
	if unit == nil || unit.HubModel == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sysvarStoreTimeout)
	defer cancel()
	if err := unit.HubModel.StoreSysvars(ctx); err != nil && logger != nil {
		logger.Warn("hub.sysvars.history_store", slog.String("central", centralName), slog.String("err", err.Error()))
	}
}
